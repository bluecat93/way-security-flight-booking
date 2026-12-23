package workflows

import (
	"context"
	"fmt"
	"testing"
	"time"

	"go.temporal.io/sdk/activity"

	"github.com/stretchr/testify/assert"
	"github.com/stretchr/testify/mock"
	"github.com/stretchr/testify/require"
	enumspb "go.temporal.io/api/enums/v1"
	"go.temporal.io/sdk/temporal"
	"go.temporal.io/sdk/testsuite"

	"flightbooking/internal/activities"
	"flightbooking/internal/shared"
)

// The fake clock starts here in every test, so times are easy to check.
var start = time.Date(2027, 1, 1, 12, 0, 0, 0, time.UTC)

const orderID = "3f9a1c2b-0000-4000-8000-000000000000"

// orderHarness runs OrderWorkflow in Temporal's test environment.
// Activities and the signals to the flight workflow are mocked, so these
// tests check only the order's own logic. The fake clock jumps straight to
// the next scheduled event, so "15 minutes" passes instantly.
type orderHarness struct {
	t    *testing.T
	env  *testsuite.TestWorkflowEnvironment
	nUpd int
}

func newOrderHarness(t *testing.T) *orderHarness {
	var ts testsuite.WorkflowTestSuite
	env := ts.NewTestWorkflowEnvironment()
	env.SetStartTime(start)
	env.RegisterActivity(&activities.Activities{})
	return &orderHarness{t: t, env: env}
}

// at runs fn when the fake clock reaches start + d.
func (h *orderHarness) at(d time.Duration, fn func()) { h.env.RegisterDelayedCallback(fn, d) }

// run executes the workflow to the end and returns its final OrderView.
func (h *orderHarness) run() shared.OrderView {
	h.env.ExecuteWorkflow(OrderWorkflow, shared.OrderWorkflowInput{OrderID: orderID, FlightID: "FB101"})
	require.True(h.t, h.env.IsWorkflowCompleted())
	require.NoError(h.t, h.env.GetWorkflowError())
	var v shared.OrderView
	require.NoError(h.t, h.env.GetWorkflowResult(&v))
	h.env.AssertExpectations(h.t)
	return v
}

// elapsed is how much fake time has passed since the start.
func (h *orderHarness) elapsed() time.Duration { return h.env.Now().Sub(start) }

func (h *orderHarness) query() shared.OrderView {
	val, err := h.env.QueryWorkflow(shared.QueryGetOrder)
	require.NoError(h.t, err)
	var v shared.OrderView
	require.NoError(h.t, val.Get(&v))
	return v
}

func (h *orderHarness) update(name string, arg any) *updateResult {
	h.nUpd++
	r := &updateResult{}
	h.env.UpdateWorkflow(name, fmt.Sprintf("upd-%d", h.nUpd), &testsuite.TestUpdateCallback{
		OnAccept:   func() {},
		OnReject:   func(err error) { r.rejected = err },
		OnComplete: func(_ any, err error) { r.completed = true; r.err = err },
	}, arg)
	return r
}

func (h *orderHarness) setSeats(seats ...string) *updateResult {
	return h.update(shared.UpdateSetSeats, shared.SetSeatsRequest{SeatIDs: seats})
}

func (h *orderHarness) pay(code string) *updateResult {
	return h.update(shared.UpdateSubmitPayment, shared.SubmitPaymentRequest{Code: code})
}

// --- mocks ---

func (h *orderHarness) holdSeatsOK() *testsuite.MockCallWrapper {
	return h.env.OnActivity(acts.HoldSeats, mock.Anything, mock.Anything).Return(nil)
}

// expectFlightSignal expects a signal (release-seats / book-seats) to
// flight-FB101 for this order.
func (h *orderHarness) expectFlightSignal(name string) *testsuite.MockCallWrapper {
	var arg any = shared.ReleaseSeatsRequest{OrderID: orderID}
	if name == shared.SignalBookSeats {
		arg = shared.BookSeatsRequest{OrderID: orderID}
	}
	return h.env.OnSignalExternalWorkflow(mock.Anything, "flight-FB101", "", name, arg).Return(nil)
}

func (h *orderHarness) payment() *testsuite.MockCallWrapper {
	return h.env.OnActivity(acts.ProcessPayment, mock.Anything, mock.Anything)
}

func (h *orderHarness) confirmationOK() {
	h.env.OnActivity(acts.SendConfirmation, mock.Anything, mock.Anything).Return(nil).Once()
}

var errDeclined = temporal.NewApplicationErrorWithOptions("payment declined", shared.ErrPaymentDeclined,
	temporal.ApplicationErrorOptions{NonRetryable: true})

func expiresAt(v shared.OrderView) time.Duration {
	if v.HoldExpiresAt == nil {
		return -1
	}
	return v.HoldExpiresAt.Sub(start)
}

// ===========================================================================

func TestOrder_StartsCreatedWithTimerRunning_ExpiresWithoutSeats(t *testing.T) {
	h := newOrderHarness(t)
	var first shared.OrderView
	h.at(time.Second, func() { first = h.query() })
	// No seats were ever held, so nothing to release.
	h.env.OnSignalExternalWorkflow(mock.Anything, mock.Anything, mock.Anything, mock.Anything, mock.Anything).Return(nil).Never()

	final := h.run()

	assert.Equal(t, shared.OrderCreated, first.Status)
	assert.Equal(t, 15*time.Minute, expiresAt(first))
	assert.Equal(t, 3, first.Payment.MaxAttempts)
	assert.Equal(t, shared.OrderExpired, final.Status)
	assert.Nil(t, final.HoldExpiresAt)
	assert.Contains(t, final.FailureReason, "15 minutes")
	assert.Equal(t, 15*time.Minute, h.elapsed())
}

// R2 + R3: seat change at minute 10 pushes expiry to minute 25; at expiry
// the seats are released.
func TestOrder_SeatChangeResetsTimer_ThenExpiresAndReleases(t *testing.T) {
	h := newOrderHarness(t)
	h.holdSeatsOK().Twice()
	h.expectFlightSignal(shared.SignalReleaseSeats).Once()

	var afterFirst, afterSecond, at24 shared.OrderView
	var r1, r2 *updateResult
	h.at(1*time.Minute, func() { r1 = h.setSeats("1A", "1B") })
	h.at(1*time.Minute+time.Second, func() { afterFirst = h.query() })
	h.at(10*time.Minute, func() { r2 = h.setSeats("2C") })
	h.at(10*time.Minute+time.Second, func() { afterSecond = h.query() })
	h.at(24*time.Minute, func() { at24 = h.query() })

	final := h.run()

	assert.NoError(t, r1.err)
	assert.NoError(t, r2.err)
	assert.Equal(t, shared.OrderSeatsHeld, afterFirst.Status)
	assert.Equal(t, []string{"1A", "1B"}, afterFirst.Seats)
	assert.Equal(t, 16*time.Minute, expiresAt(afterFirst))
	assert.Equal(t, []string{"2C"}, afterSecond.Seats)
	assert.Equal(t, 25*time.Minute, expiresAt(afterSecond))
	assert.Equal(t, shared.OrderSeatsHeld, at24.Status, "still held at minute 24")

	assert.Equal(t, shared.OrderExpired, final.Status)
	assert.Equal(t, 25*time.Minute, h.elapsed())
}

// Clearing the selection (an empty seat list) releases all the seats: the
// flight gets an empty hold, the order goes back to CREATED with no seats,
// the timer restarts, and paying is blocked until seats are picked again.
func TestOrder_ClearingAllSeats_ReleasesThemAndBlocksPayment(t *testing.T) {
	h := newOrderHarness(t)
	var holds [][]string
	h.env.OnActivity(acts.HoldSeats, mock.Anything, mock.Anything).Return(
		func(_ context.Context, in shared.HoldSeatsActivityInput) error {
			holds = append(holds, in.SeatIDs)
			return nil
		}).Twice()
	// The order holds nothing when it expires, so no release signal is sent.
	h.env.OnSignalExternalWorkflow(mock.Anything, mock.Anything, mock.Anything, mock.Anything, mock.Anything).Return(nil).Never()

	var clear, payAfter *updateResult
	var cleared shared.OrderView
	h.at(1*time.Minute, func() { h.setSeats("1A", "1B") })
	h.at(5*time.Minute, func() { clear = h.setSeats() })
	h.at(5*time.Minute+time.Second, func() { cleared = h.query() })
	h.at(6*time.Minute, func() { payAfter = h.pay("12345") })

	final := h.run()

	require.True(t, clear.completed)
	assert.NoError(t, clear.err)
	require.Len(t, holds, 2)
	assert.Empty(t, holds[1], "the flight is asked to hold nothing, which frees 1A and 1B")
	assert.Equal(t, shared.OrderCreated, cleared.Status)
	assert.Empty(t, cleared.Seats)
	assert.Equal(t, 20*time.Minute, expiresAt(cleared), "timer restarted at minute 5")
	assert.Equal(t, shared.ErrInvalidState, errorType(payAfter.rejected), "no seats → can't pay")

	assert.Equal(t, shared.OrderExpired, final.Status)
	assert.Equal(t, 20*time.Minute, h.elapsed())
}

func TestOrder_SeatUnavailable_IsPassedThroughAndStateUnchanged(t *testing.T) {
	h := newOrderHarness(t)
	h.env.OnActivity(acts.HoldSeats, mock.Anything, mock.Anything).Return(
		temporal.NewApplicationErrorWithOptions("seats 1A are no longer available", shared.ErrSeatUnavailable,
			temporal.ApplicationErrorOptions{NonRetryable: true, Details: []any{[]string{"1A"}}})).Once()

	var r *updateResult
	var after shared.OrderView
	h.at(time.Minute, func() { r = h.setSeats("1A", "1B") })
	h.at(2*time.Minute, func() { after = h.query() })
	h.run()

	require.True(t, r.completed)
	assert.Equal(t, shared.ErrSeatUnavailable, errorType(r.err))
	var appErr *temporal.ApplicationError
	require.ErrorAs(t, r.err, &appErr)
	var seats []string
	require.NoError(t, appErr.Details(&seats))
	assert.Equal(t, []string{"1A"}, seats)

	assert.Equal(t, shared.OrderCreated, after.Status)
	assert.Empty(t, after.Seats)
	assert.Equal(t, 15*time.Minute, expiresAt(after), "timer not reset by a failed change")
}

func TestOrder_ValidatorsRejectBadRequests(t *testing.T) {
	h := newOrderHarness(t)
	h.holdSeatsOK().Once()
	h.expectFlightSignal(shared.SignalReleaseSeats).Once()

	var payTooEarly, short, letters, long *updateResult
	var after shared.OrderView
	h.at(2*time.Minute, func() { payTooEarly = h.pay("12345") }) // no seats yet
	h.at(3*time.Minute, func() { h.setSeats("1A") })
	h.at(4*time.Minute, func() { short = h.pay("1234") })
	h.at(5*time.Minute, func() { letters = h.pay("abcde") })
	h.at(6*time.Minute, func() { long = h.pay("123456") })
	h.at(7*time.Minute, func() { after = h.query() })
	h.run()

	assert.Equal(t, shared.ErrInvalidState, errorType(payTooEarly.rejected))
	for _, r := range []*updateResult{short, letters, long} {
		assert.Equal(t, shared.ErrInvalidPaymentCode, errorType(r.rejected))
	}
	// D9: a badly formatted code does not use up a payment attempt.
	assert.Equal(t, 0, after.Payment.Attempts)
	assert.Equal(t, shared.OrderSeatsHeld, after.Status)
}

func TestOrder_PaymentSucceedsFirstTry(t *testing.T) {
	h := newOrderHarness(t)
	h.holdSeatsOK().Once()
	h.payment().Return(nil).Once()
	h.expectFlightSignal(shared.SignalBookSeats).Once()
	h.confirmationOK()

	var payRes *updateResult
	h.at(time.Minute, func() { h.setSeats("1A", "1B") })
	h.at(2*time.Minute, func() { payRes = h.pay("12345") })
	final := h.run()

	require.True(t, payRes.completed)
	assert.NoError(t, payRes.err)
	assert.Equal(t, shared.OrderConfirmed, final.Status)
	assert.Equal(t, 1, final.Payment.Attempts)
	assert.Equal(t, "FB-3F9A1C", final.ConfirmationCode)
	assert.Equal(t, []string{"1A", "1B"}, final.Seats)
	assert.Nil(t, final.HoldExpiresAt)
}

func TestOrder_PaymentFailsTwiceThenSucceeds(t *testing.T) {
	h := newOrderHarness(t)
	h.holdSeatsOK().Once()
	h.payment().Return(errDeclined).Twice()
	h.payment().Return(nil).Once()
	h.expectFlightSignal(shared.SignalBookSeats).Once()
	h.confirmationOK()

	h.at(time.Minute, func() { h.setSeats("1A") })
	h.at(2*time.Minute, func() { h.pay("12345") })
	final := h.run()

	assert.Equal(t, shared.OrderConfirmed, final.Status)
	assert.Equal(t, 3, final.Payment.Attempts)
	assert.Equal(t, "attempt 2: payment declined", final.Payment.LastError)
}

// R5 + R8 (spec: "After 3 failures, order fails with indicative message"):
// three declines → the order FAILS, the seats go back to the flight, and
// the reason says what happened.
func TestOrder_PaymentFailsThreeTimes_OrderFailsAndSeatsAreReleased(t *testing.T) {
	h := newOrderHarness(t)
	h.holdSeatsOK().Once()
	h.payment().Return(errDeclined).Times(3)
	h.expectFlightSignal(shared.SignalReleaseSeats).Once()

	h.at(time.Minute, func() { h.setSeats("1A") })
	h.at(2*time.Minute, func() { h.pay("00000") })
	final := h.run()

	assert.Equal(t, shared.OrderFailed, final.Status)
	assert.Equal(t, 3, final.Payment.Attempts)
	assert.Equal(t, "attempt 3: payment declined", final.Payment.LastError)
	assert.Equal(t,
		"Payment failed after 3 attempts (attempt 3: payment declined). Your seats have been released. Please start a new booking.",
		final.FailureReason)
	assert.Nil(t, final.HoldExpiresAt)
	// It ends right after the 3rd attempt (two 1-second pauses), not at the
	// 15-minute hold expiry.
	assert.Equal(t, 2*time.Minute+2*time.Second, h.elapsed())
}

// R4 + D8: an attempt that times out counts as a failed attempt, and three
// timeouts fail the order with a message that says so.
func TestOrder_PaymentTimeoutsThreeTimes_OrderFails(t *testing.T) {
	h := newOrderHarness(t)
	h.holdSeatsOK().Once()
	h.payment().Return(temporal.NewTimeoutError(enumspb.TIMEOUT_TYPE_START_TO_CLOSE, nil)).Times(3)
	h.expectFlightSignal(shared.SignalReleaseSeats).Once()

	h.at(time.Minute, func() { h.setSeats("1A") })
	h.at(2*time.Minute, func() { h.pay("99999") })
	final := h.run()

	assert.Equal(t, shared.OrderFailed, final.Status)
	assert.Equal(t, 3, final.Payment.Attempts)
	assert.Equal(t, "attempt 3: no response within 10 seconds", final.Payment.LastError)
	assert.Contains(t, final.FailureReason, "no response within 10 seconds")
}

// The payment activity is configured with the spec's 10-second limit (from
// the moment it is queued, and from the moment it starts). That Temporal
// never retries it is checked by TestOrder_PaymentErrorIsNotRetriedByTemporal
// (the test environment doesn't expose the retry policy to the activity).
func TestOrder_PaymentActivityOptions(t *testing.T) {
	h := newOrderHarness(t)
	h.holdSeatsOK().Once()
	h.expectFlightSignal(shared.SignalBookSeats).Once()
	h.confirmationOK()

	var info activity.Info
	var input shared.ProcessPaymentInput
	// A mock can return a function with the activity's signature; it runs
	// in place of the real activity, so we can look at its context.
	h.payment().Return(func(ctx context.Context, in shared.ProcessPaymentInput) error {
		info = activity.GetInfo(ctx)
		input = in
		return nil
	}).Once()

	h.at(time.Minute, func() { h.setSeats("1A") })
	h.at(2*time.Minute, func() { h.pay("12345") })
	h.run()

	assert.Equal(t, 10*time.Second, info.StartToCloseTimeout)
	assert.Equal(t, 10*time.Second, info.ScheduleToCloseTimeout, "queue time counts too")
	assert.Equal(t, shared.ProcessPaymentInput{OrderID: orderID, Code: "12345", Attempt: 1}, input)
}

// Even a retryable error (a "gateway glitch", not a decline) is not retried
// by Temporal: our loop counts it as a failed attempt and runs the next one.
// Each of our attempts calls the activity exactly once (Temporal attempt 1).
func TestOrder_PaymentErrorIsNotRetriedByTemporal(t *testing.T) {
	h := newOrderHarness(t)
	h.holdSeatsOK().Once()
	h.expectFlightSignal(shared.SignalBookSeats).Once()
	h.confirmationOK()

	type call struct {
		ourAttempt      int   // our loop's attempt number (ProcessPaymentInput.Attempt)
		temporalAttempt int32 // Temporal's retry counter for this activity call
	}
	var calls []call
	h.payment().Return(func(ctx context.Context, in shared.ProcessPaymentInput) error {
		calls = append(calls, call{in.Attempt, activity.GetInfo(ctx).Attempt})
		if in.Attempt == 1 {
			return fmt.Errorf("gateway glitch") // a plain, retryable error
		}
		return nil
	}).Twice()

	h.at(time.Minute, func() { h.setSeats("1A") })
	h.at(2*time.Minute, func() { h.pay("12345") })
	final := h.run()

	assert.Equal(t, []call{{1, 1}, {2, 1}}, calls, "attempt 1 once, then attempt 2: no Temporal retry of attempt 1")
	assert.Equal(t, shared.OrderConfirmed, final.Status)
	assert.Equal(t, 2, final.Payment.Attempts)
	assert.Equal(t, "attempt 1: payment error", final.Payment.LastError)
}

// D6: once payment starts, the hold timer stops (payment ends the order
// either way, so it never restarts). Payment starting 2 s
// before expiry and taking ~26 s must not expire the order.
func TestOrder_TimerStopsDuringPayment(t *testing.T) {
	h := newOrderHarness(t)
	h.holdSeatsOK().Once()
	h.payment().After(8 * time.Second).Return(errDeclined).Twice()
	h.payment().After(8 * time.Second).Return(nil).Once()
	h.expectFlightSignal(shared.SignalBookSeats).Once()
	h.confirmationOK()

	var during shared.OrderView
	h.at(time.Minute, func() { h.setSeats("1A") }) // expires at minute 16
	h.at(16*time.Minute-2*time.Second, func() { h.pay("12345") })
	h.at(16*time.Minute+5*time.Second, func() { during = h.query() })
	final := h.run()

	assert.Equal(t, shared.OrderPaymentPending, during.Status)
	assert.Nil(t, during.HoldExpiresAt, "no countdown while paying")
	assert.Equal(t, shared.OrderConfirmed, final.Status)
	assert.Greater(t, h.elapsed(), 16*time.Minute)
}

// If the deadline passes while a seat change is still running, the order
// waits for it; a successful change restarts the timer instead of expiring.
func TestOrder_ExpiryWaitsForSeatChangeInProgress(t *testing.T) {
	h := newOrderHarness(t)
	h.holdSeatsOK().Once()                        // minute 1: instant
	h.holdSeatsOK().After(5 * time.Second).Once() // minute 15:59: takes 5 s
	h.expectFlightSignal(shared.SignalReleaseSeats).Once()

	var busySeats, busyPay *updateResult
	h.at(time.Minute, func() { h.setSeats("1A") }) // deadline: 16:00
	h.at(16*time.Minute-time.Second, func() { h.setSeats("2A") })
	// While that change is running, other changes and payment get "Busy".
	h.at(16*time.Minute, func() { busySeats = h.setSeats("3A") })
	h.at(16*time.Minute+time.Second, func() { busyPay = h.pay("12345") })
	final := h.run()

	assert.Equal(t, shared.ErrBusy, errorType(busySeats.rejected))
	assert.Equal(t, shared.ErrBusy, errorType(busyPay.rejected))
	assert.Equal(t, shared.OrderExpired, final.Status)
	assert.Equal(t, []string{"2A"}, final.Seats)
	// The change finished at 16:04 and restarted the 15-minute timer.
	assert.Equal(t, 31*time.Minute+4*time.Second, h.elapsed())
}

func TestOrder_CustomHoldDuration(t *testing.T) {
	var ts testsuite.WorkflowTestSuite
	env := ts.NewTestWorkflowEnvironment()
	env.SetStartTime(start)
	env.RegisterActivity(&activities.Activities{})
	env.ExecuteWorkflow(OrderWorkflow, shared.OrderWorkflowInput{OrderID: orderID, FlightID: "FB101", HoldDuration: 30 * time.Second})
	var v shared.OrderView
	require.NoError(t, env.GetWorkflowResult(&v))
	assert.Equal(t, shared.OrderExpired, v.Status)
	assert.Equal(t, 30*time.Second, env.Now().Sub(start))
	assert.Contains(t, v.FailureReason, "30 seconds")
}

func TestHelpers(t *testing.T) {
	assert.Equal(t, "FB-3F9A1C", confirmationCode("3f9a1c2b-0000"))
	assert.Equal(t, "FB-AB", confirmationCode("ab"))
	assert.Equal(t, "15 minutes", humanDuration(15*time.Minute))
	assert.Equal(t, "1 minute", humanDuration(time.Minute))
	assert.Equal(t, "10 seconds", humanDuration(10*time.Second))
	assert.Equal(t, "90 seconds", humanDuration(90*time.Second))
	assert.Equal(t, "1.5s", humanDuration(1500*time.Millisecond))
}

// Debug reset while the order waits with seats held: it ends as CANCELLED
// at once, with a clear reason, and doesn't try to release seats (the
// flight already freed them).
func TestOrder_ClearedByDebugReset_WhileHoldingSeats(t *testing.T) {
	h := newOrderHarness(t)
	h.holdSeatsOK().Once()
	h.env.OnSignalExternalWorkflow(mock.Anything, mock.Anything, mock.Anything, mock.Anything, mock.Anything).Return(nil).Never()

	h.at(time.Minute, func() { h.setSeats("1A") })
	h.at(2*time.Minute, func() { h.env.SignalWorkflow(shared.SignalOrderCleared, nil) })
	final := h.run()

	assert.Equal(t, shared.OrderCancelled, final.Status)
	assert.Contains(t, final.FailureReason, "debug reset")
	assert.Nil(t, final.HoldExpiresAt)
	assert.Equal(t, 2*time.Minute, h.elapsed(), "ends right away, not at the 15-minute expiry")
}

// Debug reset during payment: the remaining attempts are skipped and the
// order is not confirmed (its seats are gone).
func TestOrder_ClearedByDebugReset_DuringPayment(t *testing.T) {
	h := newOrderHarness(t)
	h.holdSeatsOK().Once()
	h.payment().Return(errDeclined).Once()
	h.env.OnSignalExternalWorkflow(mock.Anything, mock.Anything, mock.Anything, mock.Anything, mock.Anything).Return(nil).Never()

	h.at(time.Minute, func() { h.setSeats("1A") })
	h.at(2*time.Minute, func() { h.pay("00000") })
	// Attempt 1 fails at once; the reset arrives during the 1-second pause.
	h.at(2*time.Minute+500*time.Millisecond, func() { h.env.SignalWorkflow(shared.SignalOrderCleared, nil) })
	final := h.run()

	assert.Equal(t, shared.OrderCancelled, final.Status)
	assert.Equal(t, 1, final.Payment.Attempts, "no more attempts after the reset")
}

// If HoldSeats fails in an unclear way (not "seat taken"), the order asks
// the flight what it really holds. Here the flight did hold the seats (only
// the answer was lost), so the change counts as done.
func TestOrder_HoldSeatsAnswerLost_FlightHasTheSeats_ChangeAccepted(t *testing.T) {
	h := newOrderHarness(t)
	lost := temporal.NewApplicationErrorWithOptions("answer lost", "Lost", temporal.ApplicationErrorOptions{NonRetryable: true})
	h.env.OnActivity(acts.HoldSeats, mock.Anything, mock.Anything).Return(lost).Once()
	h.env.OnActivity(acts.HeldSeats, mock.Anything, shared.HeldSeatsInput{FlightID: "FB101", OrderID: orderID}).
		Return([]string{"1B", "1A"}, nil).Once()
	h.expectFlightSignal(shared.SignalReleaseSeats).Once()

	var res *updateResult
	h.at(time.Minute, func() { res = h.setSeats("1A", "1B") })
	final := h.run()

	require.True(t, res.completed)
	assert.NoError(t, res.err)
	assert.Equal(t, []string{"1A", "1B"}, final.Seats)
	assert.Equal(t, 16*time.Minute, h.elapsed(), "the timer restarted at minute 1")
}

// Same unclear failure, but the flight does not hold the new seats: the
// user gets an error and the order keeps its old seats, like the flight.
func TestOrder_HoldSeatsAnswerLost_FlightDoesNotHaveThem_OrderUnchanged(t *testing.T) {
	h := newOrderHarness(t)
	lost := temporal.NewApplicationErrorWithOptions("answer lost", "Lost", temporal.ApplicationErrorOptions{NonRetryable: true})
	h.holdSeatsOK().Once()
	h.env.OnActivity(acts.HoldSeats, mock.Anything, mock.Anything).Return(lost).Once()
	h.env.OnActivity(acts.HeldSeats, mock.Anything, mock.Anything).Return([]string{"1A"}, nil).Once()
	h.expectFlightSignal(shared.SignalReleaseSeats).Once()

	var res *updateResult
	h.at(time.Minute, func() { h.setSeats("1A") })
	h.at(2*time.Minute, func() { res = h.setSeats("2A") })
	final := h.run()

	require.True(t, res.completed)
	assert.Error(t, res.err)
	assert.Equal(t, []string{"1A"}, final.Seats)
	assert.Equal(t, 16*time.Minute, h.elapsed(), "the timer was not restarted")
}

// A failed release signal is tried again, so seats aren't left held forever.
func TestOrder_ReleaseSignalIsRetried(t *testing.T) {
	h := newOrderHarness(t)
	h.holdSeatsOK().Once()
	h.expectFlightSignal(shared.SignalReleaseSeats).Return(fmt.Errorf("flight busy")).Once()
	h.expectFlightSignal(shared.SignalReleaseSeats).Return(nil).Once()

	h.at(time.Minute, func() { h.setSeats("1A") })
	final := h.run()

	assert.Equal(t, shared.OrderExpired, final.Status)
	assert.Equal(t, 16*time.Minute+time.Second, h.elapsed(), "one 1-second pause before the second try")
}
