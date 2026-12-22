package workflows

import (
	"errors"
	"fmt"
	"regexp"
	"strings"
	"time"

	"go.temporal.io/sdk/temporal"
	"go.temporal.io/sdk/workflow"

	"flightbooking/internal/activities"
	"flightbooking/internal/shared"
)

// paymentCodePattern: exactly 5 digits.
var paymentCodePattern = regexp.MustCompile(`^\d{5}$`)

// acts is used only to name activities in a type-safe way
// (acts.HoldSeats, acts.ProcessPayment, ...). It is never called directly:
// workflow.ExecuteActivity asks Temporal to run the activity on a worker,
// where the real *Activities (with its Temporal client) is registered.
var acts *activities.Activities

// orderState is everything the order workflow remembers.
type orderState struct {
	view         shared.OrderView
	deadline     time.Time     // when the seat hold expires (while the timer runs)
	holdDuration time.Duration // 15 minutes unless overridden for testing
	paymentCode  string
	pausedLeft   time.Duration // hold time left when payment started (timer paused)
	busy         bool          // a seat change (HoldSeats activity) is in progress
	seatsChanged bool          // set by set-seats; tells the main loop to restart the timer
	cleared      bool          // a debug reset freed this order's seats; the order must end
}

// OrderWorkflow runs one booking from start to finish. It is the "workflow
// that implements the entire order" the spec requires:
//
//  1. Seat selection: the user can set/change seats (Update "set-seats").
//     Every successful change restarts the 15-minute timer.
//  2. If the timer runs out, the seats are released and the order EXPIRES.
//  3. Payment (Update "submit-payment"): up to 3 attempts, each limited to
//     10 seconds. Success → seats booked, CONFIRMED. 3 failures → back to
//     SEATS_HELD: the seats stay held, the paused timer carries on, and
//     the user can pay again (or the hold expires as in step 2).
//
// The user's browser follows progress through the Query "get-order".
// See PROJECT_PLAN.md, Section 5.2.
func OrderWorkflow(ctx workflow.Context, input shared.OrderWorkflowInput) (shared.OrderView, error) {
	logger := workflow.GetLogger(ctx)

	o := newOrderState(ctx, input)
	if err := o.registerHandlers(ctx); err != nil {
		return shared.OrderView{}, err
	}
	logger.Info("Order started", "orderId", input.OrderID, "flightId", input.FlightID, "holdDuration", o.holdDuration)

	for {
		// ---- Phase 1: seat selection, with a timer that resets on every change.
		if err := o.waitForPaymentOrExpiry(ctx); err != nil {
			return o.snapshot(), err
		}
		if o.cleared {
			o.cancelByReset(ctx)
			break
		}
		if o.view.Status == shared.OrderExpired {
			o.releaseSeats(ctx) // give the seats back to the flight
			break
		}

		// ---- Phase 2: payment (the user submitted a code in time).
		paid := o.pay(ctx)
		if o.cleared { // a debug reset happened while paying
			o.cancelByReset(ctx)
			break
		}
		if paid {
			o.confirm(ctx)
			break
		}
		// 3 failed attempts: the order goes back to SEATS_HELD with the
		// timer running again (see pay), and we wait for the next try.
	}

	// Let any update that is still running finish before the workflow
	// closes, so no caller is left without an answer.
	if err := workflow.Await(ctx, func() bool { return workflow.AllHandlersFinished(ctx) }); err != nil {
		return o.snapshot(), err
	}
	logger.Info("Order finished", "orderId", input.OrderID, "status", o.view.Status)
	return o.snapshot(), nil
}

func newOrderState(ctx workflow.Context, input shared.OrderWorkflowInput) *orderState {
	hold := input.HoldDuration
	if hold <= 0 {
		hold = shared.DefaultHoldDuration
	}
	// workflow.Now, not time.Now: the workflow's clock is recorded in its
	// history, so on replay it returns the same time as the first run.
	now := workflow.Now(ctx)
	o := &orderState{
		holdDuration: hold,
		view: shared.OrderView{
			OrderID:   input.OrderID,
			FlightID:  input.FlightID,
			Status:    shared.OrderCreated,
			Seats:     []string{},
			Payment:   shared.PaymentView{MaxAttempts: shared.MaxPaymentAttempts},
			CreatedAt: now,
			UpdatedAt: now,
		},
	}
	// The timer starts when the order is created (decision D5), so orders
	// that never pick seats don't stay open forever.
	o.restartTimer(ctx)
	return o
}

// registerHandlers sets up the query and the two updates.
func (o *orderState) registerHandlers(ctx workflow.Context) error {
	// Query: read-only view for the browser. Works even after the workflow
	// has finished (as long as a worker is running).
	if err := workflow.SetQueryHandler(ctx, shared.QueryGetOrder, func() (shared.OrderView, error) {
		return o.snapshot(), nil
	}); err != nil {
		return err
	}

	// Update "set-seats". The validator rejects bad requests before
	// anything is recorded; the handler does the real work.
	if err := workflow.SetUpdateHandlerWithOptions(ctx, shared.UpdateSetSeats,
		o.handleSetSeats,
		workflow.UpdateHandlerOptions{Validator: o.validateSetSeats},
	); err != nil {
		return err
	}

	// Update "submit-payment".
	if err := workflow.SetUpdateHandlerWithOptions(ctx, shared.UpdateSubmitPayment,
		o.handleSubmitPayment,
		workflow.UpdateHandlerOptions{Validator: o.validateSubmitPayment},
	); err != nil {
		return err
	}

	// Signal "order-cleared": sent by the flight during a debug reset.
	// workflow.Go starts a small background routine inside the workflow
	// (deterministic, managed by Temporal) that waits for the signal.
	clearedCh := workflow.GetSignalChannel(ctx, shared.SignalOrderCleared)
	workflow.Go(ctx, func(ctx workflow.Context) {
		clearedCh.Receive(ctx, nil)
		o.cleared = true
	})
	return nil
}

// ---------------------------------------------------------------------------
// Update: set-seats
// ---------------------------------------------------------------------------

func (o *orderState) validateSetSeats(_ workflow.Context, req shared.SetSeatsRequest) error {
	switch {
	case o.view.Status != shared.OrderCreated && o.view.Status != shared.OrderSeatsHeld:
		return appError(shared.ErrInvalidState, fmt.Sprintf("seats can't be changed when the order is %s", o.view.Status))
	case o.busy:
		return appError(shared.ErrBusy, "another seat change is still in progress, try again")
	case len(req.SeatIDs) == 0:
		return appError(shared.ErrInvalidSeat, "select at least one seat")
	}
	return nil
}

func (o *orderState) handleSetSeats(ctx workflow.Context, req shared.SetSeatsRequest) (shared.OrderView, error) {
	o.busy = true
	defer func() { o.busy = false }()

	// Ask the flight to hold the seats (through the HoldSeats activity,
	// see activities/seats.go for why it's an activity).
	actCtx := workflow.WithActivityOptions(ctx, workflow.ActivityOptions{
		StartToCloseTimeout: 10 * time.Second,
		RetryPolicy: &temporal.RetryPolicy{
			MaximumAttempts: 3,
			// "Seat taken" and "invalid seat" won't fix themselves: don't retry.
			NonRetryableErrorTypes: []string{shared.ErrSeatUnavailable, shared.ErrInvalidSeat},
		},
	})
	err := workflow.ExecuteActivity(actCtx, acts.HoldSeats, shared.HoldSeatsActivityInput{
		FlightID: o.view.FlightID,
		OrderID:  o.view.OrderID,
		SeatIDs:  req.SeatIDs,
	}).Get(ctx, nil)
	if err != nil {
		return shared.OrderView{}, holdSeatsError(err)
	}

	// Safety check: the order can't have moved on meanwhile (payment and
	// expiry both wait while busy), but if it ever did, say so clearly.
	if o.view.Status != shared.OrderCreated && o.view.Status != shared.OrderSeatsHeld {
		return shared.OrderView{}, appError(shared.ErrInvalidState, "order is no longer accepting seat changes")
	}

	o.view.Seats = append([]string{}, req.SeatIDs...)
	o.view.Status = shared.OrderSeatsHeld
	o.restartTimer(ctx) // requirement: timer refreshes on seat updates
	o.seatsChanged = true
	return o.snapshot(), nil
}

// ---------------------------------------------------------------------------
// Update: submit-payment
// ---------------------------------------------------------------------------

func (o *orderState) validateSubmitPayment(_ workflow.Context, req shared.SubmitPaymentRequest) error {
	switch {
	case o.view.Status != shared.OrderSeatsHeld:
		return appError(shared.ErrInvalidState, fmt.Sprintf("payment is not possible when the order is %s", o.view.Status))
	case o.busy:
		return appError(shared.ErrBusy, "a seat change is still in progress, try again")
	case !paymentCodePattern.MatchString(req.Code):
		// Decision D9: bad format is rejected here and does NOT use an attempt.
		return appError(shared.ErrInvalidPaymentCode, "the payment code must be exactly 5 digits")
	}
	return nil
}

// handleSubmitPayment only records the code and returns at once; the main
// workflow loop notices the new status and runs the payment. That way the
// HTTP request doesn't hang for up to ~30 s, and the browser follows the
// attempts through the query instead.
func (o *orderState) handleSubmitPayment(ctx workflow.Context, req shared.SubmitPaymentRequest) (shared.OrderView, error) {
	o.paymentCode = req.Code
	o.view.Status = shared.OrderPaymentPending
	o.view.Payment.Attempts = 0 // a new round of up to 3 attempts
	o.view.Payment.LastError = ""
	// Decision D6: the timer is paused during payment. Remember how much
	// time was left, so it can carry on from there if the payment fails.
	o.pausedLeft = max(0, o.deadline.Sub(workflow.Now(ctx)))
	o.view.HoldExpiresAt = nil
	o.touch(ctx)
	return o.snapshot(), nil
}

// ---------------------------------------------------------------------------
// Phase 1: wait for payment, seat changes or expiry
// ---------------------------------------------------------------------------

// waitForPaymentOrExpiry returns when the user started payment (status
// PAYMENT_PENDING) or the hold expired (status EXPIRED).
func (o *orderState) waitForPaymentOrExpiry(ctx workflow.Context) error {
	for {
		remaining := o.deadline.Sub(workflow.Now(ctx))
		if remaining > 0 {
			// Sleep until the deadline, but wake up early if the user
			// changed seats or started paying. This is a durable timer:
			// if the worker restarts, Temporal still wakes us on time.
			woke, err := workflow.AwaitWithTimeout(ctx, remaining, func() bool {
				return o.seatsChanged || o.cleared || o.view.Status == shared.OrderPaymentPending
			})
			if err != nil {
				return err // workflow was cancelled
			}
			if woke {
				if o.cleared || o.view.Status == shared.OrderPaymentPending {
					return nil
				}
				o.seatsChanged = false // the deadline was already moved; wait again
				continue
			}
		}

		// The deadline has passed.
		if o.busy {
			// A seat change is finishing right now. Let it finish (it will
			// set a new deadline if it succeeds), then check again.
			if err := workflow.Await(ctx, func() bool { return !o.busy }); err != nil {
				return err
			}
			continue
		}
		if o.view.Status == shared.OrderPaymentPending {
			return nil // payment came in at the same moment: honour it
		}

		o.view.Status = shared.OrderExpired
		o.view.HoldExpiresAt = nil
		o.view.FailureReason = fmt.Sprintf("Your seat hold expired after %s without payment. The seats have been released.",
			humanDuration(o.holdDuration))
		o.touch(ctx)
		workflow.GetLogger(ctx).Info("Order expired", "orderId", o.view.OrderID)
		return nil
	}
}

// ---------------------------------------------------------------------------
// Phase 2: payment
// ---------------------------------------------------------------------------

// pay runs up to 3 payment attempts and reports whether one succeeded.
// Each attempt is one ProcessPayment activity limited to 10 seconds.
// If all 3 fail, the order goes back to SEATS_HELD: the seats stay held and
// the hold timer carries on with the time that was left, so the user can
// try again with the same or another code.
//
// Why a loop here instead of Temporal's built-in retry policy (decision D7):
// after each failed attempt we update the order's state, so the browser can
// show "attempt 2 of 3" and the last error while payment is still going on.
// Temporal's own retries would be invisible to the query until the end.
func (o *orderState) pay(ctx workflow.Context) bool {
	logger := workflow.GetLogger(ctx)
	actCtx := workflow.WithActivityOptions(ctx, workflow.ActivityOptions{
		// Spec: "System checks code within 10 seconds".
		StartToCloseTimeout: shared.PaymentAttemptTimeout,
		// One try per activity call: our loop below does the retrying.
		RetryPolicy: &temporal.RetryPolicy{MaximumAttempts: 1},
	})

	for attempt := 1; attempt <= shared.MaxPaymentAttempts; attempt++ {
		if o.cleared {
			return false // a debug reset happened: stop paying
		}
		o.view.Payment.Attempts = attempt
		o.touch(ctx)

		err := workflow.ExecuteActivity(actCtx, acts.ProcessPayment, shared.ProcessPaymentInput{
			OrderID: o.view.OrderID,
			Code:    o.paymentCode,
			Attempt: attempt,
		}).Get(ctx, nil)
		if err == nil {
			logger.Info("Payment succeeded", "orderId", o.view.OrderID, "attempt", attempt)
			return true
		}

		o.view.Payment.LastError = describePaymentError(attempt, err)
		o.touch(ctx)
		logger.Info("Payment attempt failed", "orderId", o.view.OrderID, "attempt", attempt, "error", err)

		if attempt < shared.MaxPaymentAttempts {
			_ = workflow.Sleep(ctx, shared.PaymentRetryDelay) // short pause before the next try
		}
	}

	logger.Info("Payment failed 3 times, seats still held", "orderId", o.view.OrderID)
	o.view.Status = shared.OrderSeatsHeld
	o.deadline = workflow.Now(ctx).Add(o.pausedLeft) // the timer carries on
	expires := o.deadline
	o.view.HoldExpiresAt = &expires
	o.touch(ctx)
	return false
}

// confirm books the seats, sends the confirmation and marks the order done.
func (o *orderState) confirm(ctx workflow.Context) {
	logger := workflow.GetLogger(ctx)

	// Signal the flight: these held seats are now booked for good.
	if err := workflow.SignalExternalWorkflow(ctx, shared.FlightWorkflowID(o.view.FlightID), "",
		shared.SignalBookSeats, shared.BookSeatsRequest{OrderID: o.view.OrderID}).Get(ctx, nil); err != nil {
		logger.Error("Could not mark seats as booked", "orderId", o.view.OrderID, "error", err)
	}

	o.view.ConfirmationCode = confirmationCode(o.view.OrderID)
	o.view.Status = shared.OrderConfirmed
	o.touch(ctx)

	// The confirmation "email". It may be retried; if it still fails the
	// booking stays valid (the user already sees the confirmation code).
	actCtx := workflow.WithActivityOptions(ctx, workflow.ActivityOptions{
		StartToCloseTimeout: 10 * time.Second,
		RetryPolicy:         &temporal.RetryPolicy{MaximumAttempts: 5},
	})
	if err := workflow.ExecuteActivity(actCtx, acts.SendConfirmation, shared.SendConfirmationInput{
		OrderID:          o.view.OrderID,
		FlightID:         o.view.FlightID,
		Seats:            o.view.Seats,
		ConfirmationCode: o.view.ConfirmationCode,
	}).Get(ctx, nil); err != nil {
		logger.Error("Confirmation could not be sent", "orderId", o.view.OrderID, "error", err)
	}
}

// cancelByReset ends the order after a debug reset. The flight already freed
// the seats, so there is nothing to release.
func (o *orderState) cancelByReset(ctx workflow.Context) {
	o.view.Status = shared.OrderCancelled
	o.view.HoldExpiresAt = nil
	o.view.FailureReason = "This booking was cleared by a debug reset of all flights. Please start a new booking."
	o.touch(ctx)
	workflow.GetLogger(ctx).Info("Order cleared by debug reset", "orderId", o.view.OrderID)
}

// releaseSeats tells the flight to free this order's held seats.
func (o *orderState) releaseSeats(ctx workflow.Context) {
	if len(o.view.Seats) == 0 {
		return // nothing was ever held
	}
	if err := workflow.SignalExternalWorkflow(ctx, shared.FlightWorkflowID(o.view.FlightID), "",
		shared.SignalReleaseSeats, shared.ReleaseSeatsRequest{OrderID: o.view.OrderID}).Get(ctx, nil); err != nil {
		workflow.GetLogger(ctx).Error("Could not release seats", "orderId", o.view.OrderID, "error", err)
	}
}

// ---------------------------------------------------------------------------
// Helpers
// ---------------------------------------------------------------------------

// restartTimer moves the deadline to "now + hold duration".
func (o *orderState) restartTimer(ctx workflow.Context) {
	o.deadline = workflow.Now(ctx).Add(o.holdDuration)
	expires := o.deadline
	o.view.HoldExpiresAt = &expires
	o.touch(ctx)
}

func (o *orderState) touch(ctx workflow.Context) { o.view.UpdatedAt = workflow.Now(ctx) }

// snapshot returns a copy, so callers can't change the workflow's state.
func (o *orderState) snapshot() shared.OrderView {
	v := o.view
	v.Seats = append([]string{}, o.view.Seats...)
	if o.view.HoldExpiresAt != nil {
		t := *o.view.HoldExpiresAt
		v.HoldExpiresAt = &t
	}
	return v
}

// holdSeatsError passes "seat taken" / "invalid seat" through to the caller
// with the same type and details (the REST API turns them into 409 / 400).
// The activity error arrives wrapped (ActivityError → ApplicationError), so
// we unwrap it and build a clean error for the update's caller.
func holdSeatsError(err error) error {
	var appErr *temporal.ApplicationError
	if errors.As(err, &appErr) {
		switch appErr.Type() {
		case shared.ErrSeatUnavailable:
			var conflicts []string
			if appErr.HasDetails() {
				_ = appErr.Details(&conflicts)
			}
			return temporal.NewApplicationErrorWithOptions(appErr.Message(), shared.ErrSeatUnavailable,
				temporal.ApplicationErrorOptions{NonRetryable: true, Details: []any{conflicts}})
		case shared.ErrInvalidSeat:
			return appError(shared.ErrInvalidSeat, appErr.Message())
		}
	}
	return temporal.NewApplicationError("could not reserve the seats right now, please try again", "HoldSeatsFailed")
}

// describePaymentError turns a failed attempt into a short message for the user.
func describePaymentError(attempt int, err error) string {
	if temporal.IsTimeoutError(err) {
		return fmt.Sprintf("attempt %d: no response within %s", attempt, humanDuration(shared.PaymentAttemptTimeout))
	}
	var appErr *temporal.ApplicationError
	if errors.As(err, &appErr) && appErr.Type() == shared.ErrPaymentDeclined {
		return fmt.Sprintf("attempt %d: payment declined", attempt)
	}
	return fmt.Sprintf("attempt %d: payment error", attempt)
}

// confirmationCode makes a short, readable booking reference from the order
// ID, e.g. "FB-3F9A1C". Derived from the ID (not random) so it is the same
// on every replay.
func confirmationCode(orderID string) string {
	id := strings.ToUpper(strings.ReplaceAll(orderID, "-", ""))
	if len(id) > 6 {
		id = id[:6]
	}
	return "FB-" + id
}

// humanDuration prints 15m as "15 minutes", 10s as "10 seconds".
func humanDuration(d time.Duration) string {
	switch {
	case d >= time.Minute && d%time.Minute == 0:
		if d == time.Minute {
			return "1 minute"
		}
		return fmt.Sprintf("%d minutes", int(d/time.Minute))
	case d >= time.Second && d%time.Second == 0:
		if d == time.Second {
			return "1 second"
		}
		return fmt.Sprintf("%d seconds", int(d/time.Second))
	default:
		return d.String()
	}
}

func appError(errType, msg string) error {
	return temporal.NewApplicationErrorWithOptions(msg, errType, temporal.ApplicationErrorOptions{NonRetryable: true})
}
