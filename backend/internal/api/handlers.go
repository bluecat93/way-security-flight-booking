// Package api is the REST server the web app talks to. It holds no state of
// its own: every request is forwarded to Temporal (start a workflow, send it
// an Update, or Query it) and the answer is returned as JSON.
package api

import (
	"context"
	"encoding/json"
	"errors"
	"log/slog"
	"net/http"
	"strings"
	"time"

	"github.com/google/uuid"
	"go.temporal.io/api/serviceerror"
	"go.temporal.io/sdk/client"
	"go.temporal.io/sdk/converter"

	"flightbooking/internal/flights"
	"flightbooking/internal/shared"
	"flightbooking/internal/workflows"
)

// TemporalClient is the part of the Temporal client the server uses.
// Depending on this small interface (instead of the full client) lets tests
// pass in a fake.
type TemporalClient interface {
	ExecuteWorkflow(ctx context.Context, options client.StartWorkflowOptions, workflow any, args ...any) (client.WorkflowRun, error)
	QueryWorkflow(ctx context.Context, workflowID string, runID string, queryType string, args ...any) (converter.EncodedValue, error)
	UpdateWorkflow(ctx context.Context, options client.UpdateWorkflowOptions) (client.WorkflowUpdateHandle, error)
	SignalWorkflow(ctx context.Context, workflowID string, runID string, signalName string, arg any) error
	CheckHealth(ctx context.Context, request *client.CheckHealthRequest) (*client.CheckHealthResponse, error)
}

// Server holds the handlers' dependencies.
type Server struct {
	temporal     TemporalClient
	holdDuration time.Duration
	logger       *slog.Logger

	// TestPaymentCodes is reported by GET /api/health, so the web app only
	// shows the test-code hint when the codes work (PAYMENT_TEST_CODES).
	TestPaymentCodes bool

	// How long createOrder keeps trying to read a brand-new order, and how
	// long to wait between tries. Tests shorten these.
	firstQueryTimeout time.Duration
	firstQueryRetry   time.Duration
}

// NewServer creates the REST server. holdDuration is passed into every new
// OrderWorkflow (the HOLD_DURATION setting; 15 minutes by default).
func NewServer(tc TemporalClient, holdDuration time.Duration, logger *slog.Logger) *Server {
	return &Server{
		temporal:          tc,
		holdDuration:      holdDuration,
		logger:            logger,
		firstQueryTimeout: 3 * time.Second,
		firstQueryRetry:   100 * time.Millisecond,
	}
}

// requestTimeout bounds how long one API call may wait on Temporal.
const requestTimeout = 15 * time.Second

// healthTimeout bounds the Temporal check in GET /api/health.
const healthTimeout = 3 * time.Second

// GET /api/health
// Checks that Temporal answers: without it nothing works, so the server
// reports 503 "unavailable" instead of "ok". Also tells the web app the
// settings it shows to the user (hold time, test payment codes).
func (s *Server) health(w http.ResponseWriter, r *http.Request) {
	ctx, cancel := context.WithTimeout(r.Context(), healthTimeout)
	defer cancel()

	status, temporalState, code := "ok", "up", http.StatusOK
	if _, err := s.temporal.CheckHealth(ctx, &client.CheckHealthRequest{}); err != nil {
		s.logger.Warn("Health check: Temporal is not reachable", "error", err)
		status, temporalState, code = "unavailable", "down", http.StatusServiceUnavailable
	}
	writeJSON(w, code, map[string]any{
		"status":              status,
		"temporal":            temporalState,
		"holdDurationSeconds": int(s.holdDuration / time.Second),
		"testPaymentCodes":    s.TestPaymentCodes,
	})
}

// GET /api/flights
func (s *Server) listFlights(w http.ResponseWriter, _ *http.Request) {
	writeJSON(w, http.StatusOK, flights.All())
}

// GET /api/flights/{flightId}/seats
func (s *Server) flightSeats(w http.ResponseWriter, r *http.Request) {
	flightID := r.PathValue("flightId")
	if _, ok := flights.Get(flightID); !ok {
		writeError(w, newAPIError(http.StatusNotFound, CodeFlightNotFound, "Flight "+flightID+" does not exist"))
		return
	}
	ctx, cancel := context.WithTimeout(r.Context(), requestTimeout)
	defer cancel()

	var view shared.FlightSeatsView
	if err := s.query(ctx, shared.FlightWorkflowID(flightID), shared.QueryGetSeats, &view); err != nil {
		s.fail(w, r, err, CodeFlightNotFound, "Flight "+flightID+" is not available right now")
		return
	}
	writeJSON(w, http.StatusOK, view)
}

// POST /api/debug/reset  (debug tool for testing and demos)
// Sends "reset-seats" to every flight: all seats become available, and any
// order that was holding seats ends as CANCELLED.
func (s *Server) debugReset(w http.ResponseWriter, r *http.Request) {
	ctx, cancel := context.WithTimeout(r.Context(), requestTimeout)
	defer cancel()

	reset := []string{}
	for _, f := range flights.All() {
		if err := s.temporal.SignalWorkflow(ctx, shared.FlightWorkflowID(f.ID), "", shared.SignalResetSeats, nil); err != nil {
			s.fail(w, r, err, CodeFlightNotFound, "Flight "+f.ID+" is not available right now")
			return
		}
		reset = append(reset, f.ID)
	}
	s.logger.Warn("Debug reset: all flights reset", "flights", reset)
	writeJSON(w, http.StatusOK, map[string][]string{"flightsReset": reset})
}

// POST /api/orders  {"flightId": "FB101"}
func (s *Server) createOrder(w http.ResponseWriter, r *http.Request) {
	var body struct {
		FlightID string `json:"flightId"`
	}
	if apiErr := decodeBody(r, &body); apiErr != nil {
		writeError(w, apiErr)
		return
	}
	if strings.TrimSpace(body.FlightID) == "" {
		writeError(w, newAPIError(http.StatusBadRequest, CodeValidation, "flightId is required"))
		return
	}
	if _, ok := flights.Get(body.FlightID); !ok {
		writeError(w, newAPIError(http.StatusNotFound, CodeFlightNotFound, "Flight "+body.FlightID+" does not exist"))
		return
	}

	ctx, cancel := context.WithTimeout(r.Context(), requestTimeout)
	defer cancel()

	orderID := uuid.NewString()
	_, err := s.temporal.ExecuteWorkflow(ctx, client.StartWorkflowOptions{
		ID:        shared.OrderWorkflowID(orderID),
		TaskQueue: shared.TaskQueue,
	}, workflows.OrderWorkflow, shared.OrderWorkflowInput{
		OrderID:      orderID,
		FlightID:     body.FlightID,
		HoldDuration: s.holdDuration,
	})
	if err != nil {
		s.fail(w, r, err, CodeOrderNotFound, "Order could not be created")
		return
	}
	s.logger.Info("Order created", "orderId", orderID, "flightId", body.FlightID)

	// The workflow was just started; a worker may need a moment to run its
	// first step before it can answer a query. Retry briefly.
	view, err := s.queryNewOrder(ctx, orderID)
	if err != nil {
		s.fail(w, r, err, CodeOrderNotFound, "Order "+orderID+" was created but can't be read yet")
		return
	}
	writeJSON(w, http.StatusCreated, view)
}

// GET /api/orders/{orderId}
func (s *Server) getOrder(w http.ResponseWriter, r *http.Request) {
	orderID := r.PathValue("orderId")
	ctx, cancel := context.WithTimeout(r.Context(), requestTimeout)
	defer cancel()

	var view shared.OrderView
	if err := s.query(ctx, shared.OrderWorkflowID(orderID), shared.QueryGetOrder, &view); err != nil {
		s.fail(w, r, err, CodeOrderNotFound, "Order "+orderID+" does not exist")
		return
	}
	writeJSON(w, http.StatusOK, view)
}

// PUT /api/orders/{orderId}/seats  {"seats": ["1A", "1B"]}
func (s *Server) setSeats(w http.ResponseWriter, r *http.Request) {
	var body shared.SetSeatsRequest
	if apiErr := decodeBody(r, &body); apiErr != nil {
		writeError(w, apiErr)
		return
	}
	if body.SeatIDs == nil {
		writeError(w, newAPIError(http.StatusBadRequest, CodeValidation, "seats is required"))
		return
	}
	s.update(w, r, shared.UpdateSetSeats, body, http.StatusOK)
}

// POST /api/orders/{orderId}/payment  {"code": "12345"}
func (s *Server) submitPayment(w http.ResponseWriter, r *http.Request) {
	var body shared.SubmitPaymentRequest
	if apiErr := decodeBody(r, &body); apiErr != nil {
		writeError(w, apiErr)
		return
	}
	// 202 Accepted: payment has started; the browser follows its progress
	// by polling GET /api/orders/{orderId}.
	s.update(w, r, shared.UpdateSubmitPayment, body, http.StatusAccepted)
}

// update sends an Update to an order's workflow and writes the resulting
// OrderView (or the mapped error).
func (s *Server) update(w http.ResponseWriter, r *http.Request, name string, arg any, okStatus int) {
	orderID := r.PathValue("orderId")
	ctx, cancel := context.WithTimeout(r.Context(), requestTimeout)
	defer cancel()

	handle, err := s.temporal.UpdateWorkflow(ctx, client.UpdateWorkflowOptions{
		WorkflowID:   shared.OrderWorkflowID(orderID),
		UpdateName:   name,
		Args:         []any{arg},
		WaitForStage: client.WorkflowUpdateStageCompleted,
	})
	var view shared.OrderView
	if err == nil {
		err = handle.Get(ctx, &view)
	}
	if err != nil {
		// Updates can't be sent to a finished workflow; Temporal reports
		// that as "not found". If the order still answers queries, it
		// exists and is simply finished: say so instead of "not found".
		var notFound *serviceerror.NotFound
		if errors.As(err, &notFound) {
			var current shared.OrderView
			if qErr := s.query(ctx, shared.OrderWorkflowID(orderID), shared.QueryGetOrder, &current); qErr == nil {
				writeError(w, newAPIError(http.StatusConflict, CodeInvalidState,
					"This order is already "+string(current.Status)+" and can't be changed"))
				return
			}
		}
		s.fail(w, r, err, CodeOrderNotFound, "Order "+orderID+" does not exist")
		return
	}
	writeJSON(w, okStatus, view)
}

// query runs a Temporal query and decodes the result into out.
func (s *Server) query(ctx context.Context, workflowID, queryType string, out any) error {
	val, err := s.temporal.QueryWorkflow(ctx, workflowID, "", queryType)
	if err != nil {
		return err
	}
	return val.Get(out)
}

// queryNewOrder queries a just-started order, retrying for a short while.
func (s *Server) queryNewOrder(ctx context.Context, orderID string) (shared.OrderView, error) {
	deadline := time.Now().Add(s.firstQueryTimeout)
	for {
		var view shared.OrderView
		err := s.query(ctx, shared.OrderWorkflowID(orderID), shared.QueryGetOrder, &view)
		if err == nil || time.Now().After(deadline) {
			return view, err
		}
		select {
		case <-ctx.Done():
			return view, ctx.Err()
		case <-time.After(s.firstQueryRetry):
		}
	}
}

// fail logs unexpected errors and writes the mapped API error.
func (s *Server) fail(w http.ResponseWriter, r *http.Request, err error, notFoundCode, notFoundMsg string) {
	apiErr := fromTemporal(err, notFoundCode, notFoundMsg)
	if apiErr.Status >= 500 {
		s.logger.Error("Request failed", "method", r.Method, "path", r.URL.Path, "error", err)
	}
	writeError(w, apiErr)
}

// decodeBody reads a JSON request body (max 64 KB).
func decodeBody(r *http.Request, out any) *apiError {
	dec := json.NewDecoder(http.MaxBytesReader(nil, r.Body, 64<<10))
	if err := dec.Decode(out); err != nil {
		return newAPIError(http.StatusBadRequest, CodeValidation, "Request body must be valid JSON")
	}
	return nil
}
