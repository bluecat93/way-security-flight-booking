package activities

import (
	"context"
	"errors"

	"go.temporal.io/sdk/activity"
	"go.temporal.io/sdk/client"
	"go.temporal.io/sdk/temporal"

	"flightbooking/internal/shared"
)

// HoldSeats asks a flight's workflow to hold seats for an order.
//
// Why an activity: a workflow cannot call another workflow's Update
// directly, and an Update is what we need here because the order must know
// right away whether it got the seats. An activity can use the Temporal
// client like any other program, so the order workflow calls this activity,
// and this activity sends the Update to the flight workflow.
func (a *Activities) HoldSeats(ctx context.Context, in shared.HoldSeatsActivityInput) error {
	logger := activity.GetLogger(ctx)

	handle, err := a.Client.UpdateWorkflow(ctx, client.UpdateWorkflowOptions{
		WorkflowID: shared.FlightWorkflowID(in.FlightID),
		UpdateName: shared.UpdateHoldSeats,
		Args:       []any{shared.HoldSeatsRequest{OrderID: in.OrderID, SeatIDs: in.SeatIDs}},
		// Wait until the flight workflow has fully handled the update.
		WaitForStage: client.WorkflowUpdateStageCompleted,
	})
	if err == nil {
		err = handle.Get(ctx, nil)
	}
	if err != nil {
		logger.Info("Hold seats failed", "orderId", in.OrderID, "seats", in.SeatIDs, "error", err)
		return asBusinessError(err)
	}
	logger.Info("Seats held", "orderId", in.OrderID, "seats", in.SeatIDs)
	return nil
}

// HeldSeats asks a flight's workflow which seats an order holds there.
// The order workflow uses it after an unclear HoldSeats failure (for
// example a timeout), when the flight may have applied the hold even
// though the answer never arrived.
func (a *Activities) HeldSeats(ctx context.Context, in shared.HeldSeatsInput) ([]string, error) {
	value, err := a.Client.QueryWorkflow(ctx, shared.FlightWorkflowID(in.FlightID), "", shared.QueryOrderSeats, in.OrderID)
	if err != nil {
		return nil, err
	}
	var seats []string
	if err := value.Get(&seats); err != nil {
		return nil, err
	}
	return seats, nil
}

// asBusinessError makes "seat taken" and "invalid seat" answers from the
// flight workflow non-retryable, keeping their type and details so the order
// workflow (and finally the REST API) can tell the user exactly what went
// wrong. Retrying would not help: the seat is still taken.
//
// Any other error (e.g. Temporal briefly unreachable) is returned as-is, so
// Temporal retries the activity according to its retry policy.
func asBusinessError(err error) error {
	var appErr *temporal.ApplicationError
	if !errors.As(err, &appErr) {
		return err
	}
	switch appErr.Type() {
	case shared.ErrSeatUnavailable:
		var conflicts []string
		if appErr.HasDetails() {
			_ = appErr.Details(&conflicts)
		}
		return temporal.NewApplicationErrorWithOptions(appErr.Message(), shared.ErrSeatUnavailable,
			temporal.ApplicationErrorOptions{NonRetryable: true, Details: []any{conflicts}})
	case shared.ErrInvalidSeat:
		return temporal.NewApplicationErrorWithOptions(appErr.Message(), shared.ErrInvalidSeat,
			temporal.ApplicationErrorOptions{NonRetryable: true})
	default:
		return err
	}
}
