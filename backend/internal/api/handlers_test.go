package api

import (
	"context"
	"encoding/json"
	"errors"
	"io"
	"log/slog"
	"net/http"
	"net/http/httptest"
	"strings"
	"testing"
	"time"

	"github.com/stretchr/testify/assert"
	"github.com/stretchr/testify/mock"
	"github.com/stretchr/testify/require"
	enumspb "go.temporal.io/api/enums/v1"
	"go.temporal.io/api/serviceerror"
	"go.temporal.io/sdk/client"
	"go.temporal.io/sdk/converter"
	"go.temporal.io/sdk/mocks"
	"go.temporal.io/sdk/temporal"

	"flightbooking/internal/shared"
)

var quietLogger = slog.New(slog.NewTextHandler(io.Discard, nil))

// newTestServer returns the HTTP handler backed by a mock Temporal client.
func newTestServer(t *testing.T) (http.Handler, *mocks.Client) {
	tc := &mocks.Client{}
	t.Cleanup(func() { tc.AssertExpectations(t) })
	s := NewServer(tc, 30*time.Second, quietLogger)
	s.firstQueryRetry = time.Millisecond
	s.firstQueryTimeout = 200 * time.Millisecond
	return s.Handler(), tc
}

// encoded wraps a Go value the way Temporal returns query results.
func encoded(t *testing.T, v any) converter.EncodedValue {
	p, err := converter.GetDefaultDataConverter().ToPayloads(v)
	require.NoError(t, err)
	return client.NewValue(p)
}

func do(h http.Handler, method, path, body string) *httptest.ResponseRecorder {
	var r io.Reader
	if body != "" {
		r = strings.NewReader(body)
	}
	req := httptest.NewRequest(method, path, r)
	rec := httptest.NewRecorder()
	h.ServeHTTP(rec, req)
	return rec
}

// errorBody decodes {"error": {...}}.
type errorBody struct {
	Error struct {
		Code    string         `json:"code"`
		Message string         `json:"message"`
		Details map[string]any `json:"details"`
	} `json:"error"`
}

func decodeError(t *testing.T, rec *httptest.ResponseRecorder) errorBody {
	t.Helper()
	var b errorBody
	require.NoError(t, json.Unmarshal(rec.Body.Bytes(), &b), rec.Body.String())
	return b
}

var sampleOrder = shared.OrderView{
	OrderID: "abc", FlightID: "FB101", Status: shared.OrderSeatsHeld, Seats: []string{"1A"},
	Payment: shared.PaymentView{MaxAttempts: 3},
}

// mockUpdate makes UpdateWorkflow return a handle whose Get fills in view or returns err.
func mockUpdate(tc *mocks.Client, updateName string, view shared.OrderView, err error) {
	handle := &mocks.WorkflowUpdateHandle{}
	handle.On("Get", mock.Anything, mock.Anything).Run(func(args mock.Arguments) {
		if err == nil {
			*args.Get(1).(*shared.OrderView) = view
		}
	}).Return(err)
	tc.On("UpdateWorkflow", mock.Anything, mock.MatchedBy(func(o client.UpdateWorkflowOptions) bool {
		return o.WorkflowID == "order-abc" && o.UpdateName == updateName &&
			o.WaitForStage == client.WorkflowUpdateStageCompleted
	})).Return(handle, nil).Once()
}

// ---------------------------------------------------------------------------

func TestHealthAndServerTimeHeader(t *testing.T) {
	h, tc := newTestServer(t)
	tc.On("CheckHealth", mock.Anything, mock.Anything).Return(&client.CheckHealthResponse{}, nil).Once()
	rec := do(h, "GET", "/api/health", "")
	assert.Equal(t, http.StatusOK, rec.Code)
	assert.JSONEq(t, `{"status":"ok","temporal":"up","holdDurationSeconds":30,"testPaymentCodes":false}`, rec.Body.String())
	assert.Equal(t, "application/json", rec.Header().Get("Content-Type"))

	_, err := time.Parse(time.RFC3339Nano, rec.Header().Get("X-Server-Time"))
	assert.NoError(t, err, "X-Server-Time must be RFC 3339")

	// Also on error responses and on 404s from the router itself.
	assert.NotEmpty(t, do(h, "GET", "/api/flights/NOPE/seats", "").Header().Get("X-Server-Time"))
	assert.NotEmpty(t, do(h, "GET", "/api/nope", "").Header().Get("X-Server-Time"))
}

// When Temporal can't be reached, health says so with a 503 instead of "ok".
func TestHealth_TemporalDownIs503(t *testing.T) {
	h, tc := newTestServer(t)
	tc.On("CheckHealth", mock.Anything, mock.Anything).Return(nil, errors.New("connection refused")).Once()
	rec := do(h, "GET", "/api/health", "")
	assert.Equal(t, http.StatusServiceUnavailable, rec.Code)
	assert.JSONEq(t, `{"status":"unavailable","temporal":"down","holdDurationSeconds":30,"testPaymentCodes":false}`, rec.Body.String())
}

// The header is stamped when the response is sent, after slow Temporal calls.
func TestServerTimeIsTakenWhenResponding(t *testing.T) {
	slow := http.HandlerFunc(func(w http.ResponseWriter, _ *http.Request) {
		time.Sleep(50 * time.Millisecond)
		writeJSON(w, http.StatusOK, "ok")
	})
	before := time.Now()
	rec := httptest.NewRecorder()
	withServerTime(slow).ServeHTTP(rec, httptest.NewRequest("GET", "/", nil))
	stamped, err := time.Parse(time.RFC3339Nano, rec.Header().Get("X-Server-Time"))
	require.NoError(t, err)
	assert.GreaterOrEqual(t, stamped.Sub(before), 50*time.Millisecond)
}

func TestListFlights(t *testing.T) {
	h, _ := newTestServer(t)
	rec := do(h, "GET", "/api/flights", "")
	require.Equal(t, http.StatusOK, rec.Code)
	var flights []shared.Flight
	require.NoError(t, json.Unmarshal(rec.Body.Bytes(), &flights))
	assert.Len(t, flights, 3)
	assert.Equal(t, "FB101", flights[0].ID)
}

func TestFlightSeats(t *testing.T) {
	h, tc := newTestServer(t)
	view := shared.FlightSeatsView{FlightID: "FB101", Seats: []shared.SeatView{
		{SeatID: "1A", Row: 1, Letter: "A", Status: shared.SeatHeld, OrderID: "secret-order"},
	}}
	tc.On("QueryWorkflow", mock.Anything, "flight-FB101", "", shared.QueryGetSeats).Return(encoded(t, view), nil).Once()

	rec := do(h, "GET", "/api/flights/FB101/seats", "")
	require.Equal(t, http.StatusOK, rec.Code)
	assert.JSONEq(t, `{"flightId":"FB101","seats":[{"seatId":"1A","row":1,"letter":"A","status":"held"}]}`, rec.Body.String())
	assert.NotContains(t, rec.Body.String(), "secret-order", "other users' order IDs must not leak")
}

func TestFlightSeats_UnknownFlight(t *testing.T) {
	h, _ := newTestServer(t)
	rec := do(h, "GET", "/api/flights/NOPE/seats", "")
	assert.Equal(t, http.StatusNotFound, rec.Code)
	assert.Equal(t, CodeFlightNotFound, decodeError(t, rec).Error.Code)
}

func TestCreateOrder(t *testing.T) {
	h, tc := newTestServer(t)
	run := &mocks.WorkflowRun{}
	var startedID string
	tc.On("ExecuteWorkflow", mock.Anything, mock.MatchedBy(func(o client.StartWorkflowOptions) bool {
		startedID = o.ID
		return strings.HasPrefix(o.ID, "order-") && o.TaskQueue == shared.TaskQueue
	}), mock.Anything, mock.MatchedBy(func(in shared.OrderWorkflowInput) bool {
		return in.FlightID == "FB101" && in.HoldDuration == 30*time.Second && "order-"+in.OrderID == startedID
	})).Return(run, nil).Once()

	created := shared.OrderView{OrderID: "x", FlightID: "FB101", Status: shared.OrderCreated, Seats: []string{}}
	// First query fails (worker hasn't run the workflow yet), second succeeds.
	tc.On("QueryWorkflow", mock.Anything, mock.Anything, "", shared.QueryGetOrder).Return(nil, errors.New("not ready")).Once()
	tc.On("QueryWorkflow", mock.Anything, mock.Anything, "", shared.QueryGetOrder).Return(encoded(t, created), nil).Once()

	rec := do(h, "POST", "/api/orders", `{"flightId":"FB101"}`)
	require.Equal(t, http.StatusCreated, rec.Code, rec.Body.String())
	var got shared.OrderView
	require.NoError(t, json.Unmarshal(rec.Body.Bytes(), &got))
	assert.Equal(t, shared.OrderCreated, got.Status)
}

func TestCreateOrder_BadRequests(t *testing.T) {
	h, _ := newTestServer(t)
	cases := []struct {
		body   string
		status int
		code   string
	}{
		{`not json`, http.StatusBadRequest, CodeValidation},
		{`{}`, http.StatusBadRequest, CodeValidation},
		{`{"flightId":"  "}`, http.StatusBadRequest, CodeValidation},
		{`{"flightId":"NOPE"}`, http.StatusNotFound, CodeFlightNotFound},
	}
	for _, c := range cases {
		rec := do(h, "POST", "/api/orders", c.body)
		assert.Equal(t, c.status, rec.Code, c.body)
		assert.Equal(t, c.code, decodeError(t, rec).Error.Code, c.body)
	}
}

func TestGetOrder(t *testing.T) {
	h, tc := newTestServer(t)
	tc.On("QueryWorkflow", mock.Anything, "order-abc", "", shared.QueryGetOrder).Return(encoded(t, sampleOrder), nil).Once()
	rec := do(h, "GET", "/api/orders/abc", "")
	require.Equal(t, http.StatusOK, rec.Code)
	var got shared.OrderView
	require.NoError(t, json.Unmarshal(rec.Body.Bytes(), &got))
	assert.Equal(t, sampleOrder.Seats, got.Seats)
}

func TestGetOrder_NotFound(t *testing.T) {
	h, tc := newTestServer(t)
	tc.On("QueryWorkflow", mock.Anything, "order-nope", "", shared.QueryGetOrder).
		Return(nil, serviceerror.NewNotFound("workflow not found")).Once()
	rec := do(h, "GET", "/api/orders/nope", "")
	assert.Equal(t, http.StatusNotFound, rec.Code)
	assert.Equal(t, CodeOrderNotFound, decodeError(t, rec).Error.Code)
}

func TestSetSeats_OK(t *testing.T) {
	h, tc := newTestServer(t)
	mockUpdate(tc, shared.UpdateSetSeats, sampleOrder, nil)
	rec := do(h, "PUT", "/api/orders/abc/seats", `{"seats":["1A"]}`)
	assert.Equal(t, http.StatusOK, rec.Code, rec.Body.String())
}

// An empty list is a valid request (it releases all the order's seats), so
// the server passes it on to the workflow instead of rejecting it.
func TestSetSeats_EmptyListIsPassedOn(t *testing.T) {
	h, tc := newTestServer(t)
	mockUpdate(tc, shared.UpdateSetSeats, sampleOrder, nil)
	rec := do(h, "PUT", "/api/orders/abc/seats", `{"seats":[]}`)
	assert.Equal(t, http.StatusOK, rec.Code, rec.Body.String())
}

func TestSetSeats_MissingField(t *testing.T) {
	h, _ := newTestServer(t)
	rec := do(h, "PUT", "/api/orders/abc/seats", `{}`)
	assert.Equal(t, http.StatusBadRequest, rec.Code)
	assert.Equal(t, CodeValidation, decodeError(t, rec).Error.Code)
}

func TestSubmitPayment_Accepted(t *testing.T) {
	h, tc := newTestServer(t)
	paying := sampleOrder
	paying.Status = shared.OrderPaymentPending
	mockUpdate(tc, shared.UpdateSubmitPayment, paying, nil)
	rec := do(h, "POST", "/api/orders/abc/payment", `{"code":"12345"}`)
	assert.Equal(t, http.StatusAccepted, rec.Code, rec.Body.String())
}

// Every error type from the workflows maps to the right HTTP status and code.
func TestErrorMapping(t *testing.T) {
	cases := []struct {
		err    error
		status int
		code   string
	}{
		{temporal.NewApplicationErrorWithOptions("seats 1A are no longer available", shared.ErrSeatUnavailable,
			temporal.ApplicationErrorOptions{Details: []any{[]string{"1A"}}}), http.StatusConflict, CodeSeatUnavailable},
		{temporal.NewApplicationError("bad seat", shared.ErrInvalidSeat), http.StatusBadRequest, CodeInvalidSeat},
		{temporal.NewApplicationError("finished", shared.ErrInvalidState), http.StatusConflict, CodeInvalidState},
		{temporal.NewApplicationError("busy", shared.ErrBusy), http.StatusConflict, CodeBusy},
		{temporal.NewApplicationError("5 digits", shared.ErrInvalidPaymentCode), http.StatusBadRequest, CodeInvalidPaymentCode},
		{temporal.NewApplicationError("boom", "SomethingElse"), http.StatusInternalServerError, CodeInternal},
		{errors.New("connection refused"), http.StatusInternalServerError, CodeInternal},
	}
	for _, c := range cases {
		t.Run(c.code, func(t *testing.T) {
			h, tc := newTestServer(t)
			mockUpdate(tc, shared.UpdateSetSeats, shared.OrderView{}, c.err)
			rec := do(h, "PUT", "/api/orders/abc/seats", `{"seats":["1A"]}`)
			assert.Equal(t, c.status, rec.Code)
			body := decodeError(t, rec)
			assert.Equal(t, c.code, body.Error.Code)
			assert.NotEmpty(t, body.Error.Message)
			if c.code == CodeSeatUnavailable {
				assert.Equal(t, []any{"1A"}, body.Error.Details["seats"])
			}
			if c.status == http.StatusInternalServerError {
				assert.NotContains(t, body.Error.Message, "connection refused", "internal details stay internal")
			}
		})
	}
}

// Updates can't reach a finished workflow; if the order exists, answer 409.
func TestUpdate_FinishedOrderIs409(t *testing.T) {
	h, tc := newTestServer(t)
	tc.On("UpdateWorkflow", mock.Anything, mock.Anything).
		Return(nil, serviceerror.NewNotFound("workflow execution already completed")).Once()
	done := sampleOrder
	done.Status = shared.OrderConfirmed
	tc.On("QueryWorkflow", mock.Anything, "order-abc", "", shared.QueryGetOrder).Return(encoded(t, done), nil).Once()

	rec := do(h, "PUT", "/api/orders/abc/seats", `{"seats":["1A"]}`)
	assert.Equal(t, http.StatusConflict, rec.Code)
	body := decodeError(t, rec)
	assert.Equal(t, CodeInvalidState, body.Error.Code)
	assert.Contains(t, body.Error.Message, "CONFIRMED")
}

func TestUpdate_UnknownOrderIs404(t *testing.T) {
	h, tc := newTestServer(t)
	tc.On("UpdateWorkflow", mock.Anything, mock.Anything).Return(nil, serviceerror.NewNotFound("not found")).Once()
	tc.On("QueryWorkflow", mock.Anything, "order-abc", "", shared.QueryGetOrder).Return(nil, serviceerror.NewNotFound("not found")).Once()
	rec := do(h, "POST", "/api/orders/abc/payment", `{"code":"12345"}`)
	assert.Equal(t, http.StatusNotFound, rec.Code)
	assert.Equal(t, CodeOrderNotFound, decodeError(t, rec).Error.Code)
}

func TestCORSPreflight(t *testing.T) {
	h, _ := newTestServer(t)
	req := httptest.NewRequest("OPTIONS", "/api/orders", nil)
	req.Header.Set("Origin", "http://localhost:5173")
	rec := httptest.NewRecorder()
	h.ServeHTTP(rec, req)
	assert.Equal(t, http.StatusNoContent, rec.Code)
	assert.Equal(t, "http://localhost:5173", rec.Header().Get("Access-Control-Allow-Origin"))
}

func TestUnknownRouteIs404(t *testing.T) {
	h, _ := newTestServer(t)
	assert.Equal(t, http.StatusNotFound, do(h, "GET", "/api/nope", "").Code)
	assert.Equal(t, http.StatusMethodNotAllowed, do(h, "DELETE", "/api/orders/abc", "").Code)
}

func TestEnsureFlightWorkflows(t *testing.T) {
	tc := &mocks.Client{}
	run := &mocks.WorkflowRun{}
	run.On("GetID").Return("flight-x")
	run.On("GetRunID").Return("run-x")
	tc.On("ExecuteWorkflow", mock.Anything, mock.MatchedBy(func(o client.StartWorkflowOptions) bool {
		return strings.HasPrefix(o.ID, "flight-FB") &&
			o.TaskQueue == shared.TaskQueue &&
			o.WorkflowIDConflictPolicy == enumspb.WORKFLOW_ID_CONFLICT_POLICY_USE_EXISTING
	}), mock.Anything, mock.Anything).Return(run, nil).Times(3)

	require.NoError(t, EnsureFlightWorkflows(context.Background(), tc, quietLogger))
	tc.AssertExpectations(t)
}

// POST /api/debug/reset signals "reset-seats" to every flight.
func TestDebugReset(t *testing.T) {
	h, tc := newTestServer(t)
	for _, id := range []string{"flight-FB101", "flight-FB202", "flight-FB303"} {
		tc.On("SignalWorkflow", mock.Anything, id, "", shared.SignalResetSeats, nil).Return(nil).Once()
	}

	rec := do(h, http.MethodPost, "/api/debug/reset", "")

	require.Equal(t, http.StatusOK, rec.Code, rec.Body.String())
	assert.JSONEq(t, `{"flightsReset":["FB101","FB202","FB303"]}`, rec.Body.String())
}

func TestDebugReset_TemporalDown(t *testing.T) {
	h, tc := newTestServer(t)
	tc.On("SignalWorkflow", mock.Anything, "flight-FB101", "", shared.SignalResetSeats, nil).
		Return(errors.New("connection refused")).Once()

	rec := do(h, http.MethodPost, "/api/debug/reset", "")

	assert.Equal(t, http.StatusInternalServerError, rec.Code)
	assert.Equal(t, "INTERNAL", decodeError(t, rec).Error.Code)
}
