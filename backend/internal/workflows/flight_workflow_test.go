package workflows

import (
	"errors"
	"fmt"
	"testing"
	"time"

	"github.com/stretchr/testify/assert"
	"github.com/stretchr/testify/mock"
	"github.com/stretchr/testify/require"
	"go.temporal.io/sdk/temporal"
	"go.temporal.io/sdk/testsuite"

	"flightbooking/internal/flights"
	"flightbooking/internal/shared"
)

// flightHarness runs FlightWorkflow in Temporal's test environment.
// The test environment fakes the clock: "1 minute later" happens instantly.
// We schedule each step of a test one fake minute apart, because a signal
// sent in one step is only processed before the next step runs.
type flightHarness struct {
	t     *testing.T
	env   *testsuite.TestWorkflowEnvironment
	steps []func()
	nUpd  int
}

func newFlightHarness(t *testing.T) *flightHarness {
	var ts testsuite.WorkflowTestSuite
	return &flightHarness{t: t, env: ts.NewTestWorkflowEnvironment()}
}

// step adds something to do at the next fake minute.
func (h *flightHarness) step(fn func()) { h.steps = append(h.steps, fn) }

// run starts the workflow, plays all steps, then cancels the workflow
// (FlightWorkflow runs forever, so the test has to stop it).
func (h *flightHarness) run() {
	for i, fn := range h.steps {
		h.env.RegisterDelayedCallback(fn, time.Duration(i+1)*time.Minute)
	}
	h.env.RegisterDelayedCallback(h.env.CancelWorkflow, time.Duration(len(h.steps)+1)*time.Minute)

	flight, ok := flights.Get("FB101")
	require.True(h.t, ok)
	h.env.ExecuteWorkflow(FlightWorkflow, shared.FlightWorkflowInput{Flight: flight})
	require.True(h.t, h.env.IsWorkflowCompleted())
}

// updateResult records what happened to one hold-seats update.
type updateResult struct {
	rejected  error // set if the validator rejected it
	completed bool
	err       error // set if the handler returned an error
}

// hold sends a hold-seats update. Check the result after run().
func (h *flightHarness) hold(orderID string, seats ...string) *updateResult {
	h.nUpd++
	r := &updateResult{}
	h.env.UpdateWorkflow(shared.UpdateHoldSeats, fmt.Sprintf("upd-%d", h.nUpd), &testsuite.TestUpdateCallback{
		OnAccept:   func() {},
		OnReject:   func(err error) { r.rejected = err },
		OnComplete: func(_ any, err error) { r.completed = true; r.err = err },
	}, shared.HoldSeatsRequest{OrderID: orderID, SeatIDs: seats})
	return r
}

// seats queries the seat map and returns seatID → status/order.
func (h *flightHarness) seats() map[string]shared.SeatView {
	val, err := h.env.QueryWorkflow(shared.QueryGetSeats)
	require.NoError(h.t, err)
	var view shared.FlightSeatsView
	require.NoError(h.t, val.Get(&view))
	out := map[string]shared.SeatView{}
	for _, s := range view.Seats {
		out[s.SeatID] = s
	}
	return out
}

// errorType returns the Temporal ApplicationError type of err ("" if none).
func errorType(err error) string {
	var appErr *temporal.ApplicationError
	if errors.As(err, &appErr) {
		return appErr.Type()
	}
	return ""
}

func assertStatus(t *testing.T, seats map[string]shared.SeatView, status shared.SeatStatus, ids ...string) {
	t.Helper()
	for _, id := range ids {
		assert.Equal(t, status, seats[id].Status, "seat %s", id)
	}
}

func TestFlight_AllSeatsAvailableAtStart_SortedInDisplayOrder(t *testing.T) {
	h := newFlightHarness(t)
	var view shared.FlightSeatsView
	h.step(func() {
		val, err := h.env.QueryWorkflow(shared.QueryGetSeats)
		require.NoError(t, err)
		require.NoError(t, val.Get(&view))
	})
	h.run()

	require.Len(t, view.Seats, 60)
	assert.Equal(t, "FB101", view.FlightID)
	assert.Equal(t, "1A", view.Seats[0].SeatID)
	assert.Equal(t, "1B", view.Seats[1].SeatID)
	assert.Equal(t, "2A", view.Seats[6].SeatID)
	assert.Equal(t, "10F", view.Seats[59].SeatID)
	assert.Equal(t, 10, view.Seats[59].Row)
	assert.Equal(t, "F", view.Seats[59].Letter)
	for _, s := range view.Seats {
		assert.Equal(t, shared.SeatAvailable, s.Status)
	}
}

func TestFlight_HoldSeats(t *testing.T) {
	h := newFlightHarness(t)
	var r *updateResult
	var seats map[string]shared.SeatView
	h.step(func() { r = h.hold("order-1", "1A", "1B") })
	h.step(func() { seats = h.seats() })
	h.run()

	require.True(t, r.completed)
	assert.NoError(t, r.err)
	assertStatus(t, seats, shared.SeatHeld, "1A", "1B")
	assertStatus(t, seats, shared.SeatAvailable, "1C")
	// Note: SeatView.OrderID is tagged json:"-", so it never leaves the
	// workflow (not even in query results). Ownership is tested by behaviour.
}

func TestFlight_ConflictIsAllOrNothing(t *testing.T) {
	h := newFlightHarness(t)
	var second *updateResult
	var seats map[string]shared.SeatView
	h.step(func() { h.hold("order-1", "1A", "1C") })
	// order-2 wants 1A, 1B, 1C: 1A and 1C are taken, 1B is free.
	h.step(func() { second = h.hold("order-2", "1C", "1B", "1A") })
	h.step(func() { seats = h.seats() })
	h.run()

	require.True(t, second.completed)
	require.Error(t, second.err)
	assert.Equal(t, shared.ErrSeatUnavailable, errorType(second.err))

	var appErr *temporal.ApplicationError
	require.True(t, errors.As(second.err, &appErr))
	var conflicts []string
	require.NoError(t, appErr.Details(&conflicts))
	assert.Equal(t, []string{"1A", "1C"}, conflicts, "conflicts listed in display order")

	// Nothing changed: 1B was NOT grabbed by order-2; 1A and 1C still held.
	assertStatus(t, seats, shared.SeatAvailable, "1B")
	assertStatus(t, seats, shared.SeatHeld, "1A", "1C")
}

func TestFlight_ReholdReplacesPreviousSelection(t *testing.T) {
	h := newFlightHarness(t)
	var afterSwap, afterSuperset, afterSubset map[string]shared.SeatView
	var swap, superset, subset *updateResult
	h.step(func() { h.hold("order-1", "1A", "1B") })
	h.step(func() { swap = h.hold("order-1", "2A", "2B") })
	h.step(func() { afterSwap = h.seats() })
	h.step(func() { superset = h.hold("order-1", "2A", "2B", "2C") })
	h.step(func() { afterSuperset = h.seats() })
	h.step(func() { subset = h.hold("order-1", "2B") })
	h.step(func() { afterSubset = h.seats() })
	h.run()

	for _, r := range []*updateResult{swap, superset, subset} {
		require.True(t, r.completed)
		assert.NoError(t, r.err)
	}
	assertStatus(t, afterSwap, shared.SeatAvailable, "1A", "1B")
	assertStatus(t, afterSwap, shared.SeatHeld, "2A", "2B")
	assertStatus(t, afterSuperset, shared.SeatHeld, "2A", "2B", "2C")
	assertStatus(t, afterSubset, shared.SeatHeld, "2B")
	assertStatus(t, afterSubset, shared.SeatAvailable, "2A", "2C")
}

// An empty hold releases every seat the order holds, and only its own.
func TestFlight_EmptyHoldReleasesAllTheOrdersSeats(t *testing.T) {
	h := newFlightHarness(t)
	var clear *updateResult
	var after map[string]shared.SeatView
	h.step(func() { h.hold("order-1", "1A", "1B") })
	h.step(func() { h.hold("order-2", "2A") })
	h.step(func() { clear = h.hold("order-1") })
	h.step(func() { after = h.seats() })
	h.run()

	require.True(t, clear.completed)
	assert.NoError(t, clear.err)
	assertStatus(t, after, shared.SeatAvailable, "1A", "1B")
	assertStatus(t, after, shared.SeatHeld, "2A")
}

func TestFlight_ValidatorRejectsBadRequests(t *testing.T) {
	cases := map[string]shared.HoldSeatsRequest{
		"unknown seat":   {OrderID: "order-1", SeatIDs: []string{"1A", "11A"}},
		"duplicate seat": {OrderID: "order-1", SeatIDs: []string{"1A", "1A"}},
		"no order id":    {OrderID: "", SeatIDs: []string{"1A"}},
	}
	for name, req := range cases {
		t.Run(name, func(t *testing.T) {
			h := newFlightHarness(t)
			var r *updateResult
			var seats map[string]shared.SeatView
			h.step(func() { r = h.hold(req.OrderID, req.SeatIDs...) })
			h.step(func() { seats = h.seats() })
			h.run()

			require.Error(t, r.rejected, "validator should reject")
			assert.False(t, r.completed)
			assert.Equal(t, shared.ErrInvalidSeat, errorType(r.rejected))
			assertStatus(t, seats, shared.SeatAvailable, "1A")
		})
	}
}

func TestFlight_ReleaseAndBook(t *testing.T) {
	h := newFlightHarness(t)
	var afterRelease, afterBook, afterLateRelease map[string]shared.SeatView
	var grabBooked *updateResult

	h.step(func() { h.hold("order-1", "1A", "1B") })
	h.step(func() { h.hold("order-2", "3C") })
	h.step(func() {
		h.env.SignalWorkflow(shared.SignalReleaseSeats, shared.ReleaseSeatsRequest{OrderID: "order-1"})
	})
	h.step(func() { afterRelease = h.seats() })
	h.step(func() {
		h.env.SignalWorkflow(shared.SignalBookSeats, shared.BookSeatsRequest{OrderID: "order-2"})
	})
	h.step(func() { afterBook = h.seats() })
	// Booked seats can't be held by anyone else.
	h.step(func() { grabBooked = h.hold("order-3", "3C") })
	// A release after booking must not un-book. Unknown orders are a no-op.
	h.step(func() {
		h.env.SignalWorkflow(shared.SignalReleaseSeats, shared.ReleaseSeatsRequest{OrderID: "order-2"})
	})
	h.step(func() {
		h.env.SignalWorkflow(shared.SignalReleaseSeats, shared.ReleaseSeatsRequest{OrderID: "nobody"})
	})
	h.step(func() { afterLateRelease = h.seats() })
	h.run()

	assertStatus(t, afterRelease, shared.SeatAvailable, "1A", "1B")
	assertStatus(t, afterRelease, shared.SeatHeld, "3C")
	assertStatus(t, afterBook, shared.SeatBooked, "3C")
	require.True(t, grabBooked.completed)
	assert.Equal(t, shared.ErrSeatUnavailable, errorType(grabBooked.err))
	assertStatus(t, afterLateRelease, shared.SeatBooked, "3C")
}

func TestFlight_SameOrderCanReholdItsOwnSeats(t *testing.T) {
	h := newFlightHarness(t)
	var again *updateResult
	h.step(func() { h.hold("order-1", "5D") })
	h.step(func() { again = h.hold("order-1", "5D") })
	h.run()

	require.True(t, again.completed)
	assert.NoError(t, again.err)
}

// Debug reset: every seat (held or booked) becomes available, and each order
// that was holding seats gets an "order-cleared" signal (once, even with
// several seats). Booked seats belong to finished orders: no signal.
func TestFlight_DebugResetFreesAllSeatsAndTellsHolders(t *testing.T) {
	h := newFlightHarness(t)
	for _, id := range []string{"order-1", "order-2"} {
		h.env.OnSignalExternalWorkflow(mock.Anything, shared.OrderWorkflowID(id), "", shared.SignalOrderCleared, nil).
			Return(nil).Once()
	}
	var after map[string]shared.SeatView

	h.step(func() { h.hold("order-1", "1A", "1B") })
	h.step(func() { h.hold("order-2", "3C") })
	h.step(func() { h.hold("order-3", "5D") })
	h.step(func() {
		h.env.SignalWorkflow(shared.SignalBookSeats, shared.BookSeatsRequest{OrderID: "order-3"})
	})
	h.step(func() { h.env.SignalWorkflow(shared.SignalResetSeats, nil) })
	h.step(func() { after = h.seats() })
	h.run()

	assertStatus(t, after, shared.SeatAvailable, "1A", "1B", "3C", "5D")
	h.env.AssertExpectations(t)
}

// Query get-order-seats lists only the seats one order holds.
func TestFlight_OrderSeatsQuery(t *testing.T) {
	h := newFlightHarness(t)
	orderSeats := func(orderID string) []string {
		val, err := h.env.QueryWorkflow(shared.QueryOrderSeats, orderID)
		require.NoError(t, err)
		var seats []string
		require.NoError(t, val.Get(&seats))
		return seats
	}
	var o1, o2, nobody, afterBook []string
	h.step(func() { h.hold("o1", "2B", "1A") })
	h.step(func() { h.hold("o2", "3C") })
	h.step(func() { o1, o2, nobody = orderSeats("o1"), orderSeats("o2"), orderSeats("nobody") })
	h.step(func() { h.env.SignalWorkflow(shared.SignalBookSeats, shared.BookSeatsRequest{OrderID: "o1"}) })
	h.step(func() { afterBook = orderSeats("o1") })
	h.run()

	assert.Equal(t, []string{"1A", "2B"}, o1)
	assert.Equal(t, []string{"3C"}, o2)
	assert.Empty(t, nobody)
	assert.Empty(t, afterBook, "booked seats are no longer held")
}
