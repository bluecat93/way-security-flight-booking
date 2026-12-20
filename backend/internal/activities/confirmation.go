package activities

import (
	"context"
	"strings"

	"go.temporal.io/sdk/activity"

	"flightbooking/internal/shared"
)

// SendConfirmation "sends" the booking confirmation. In this assignment it
// only writes a log line; a real system would send an email or SMS here.
// It is still an activity, because sending a message is a side effect that
// can fail and should be retried — exactly what activities are for.
func (a *Activities) SendConfirmation(ctx context.Context, in shared.SendConfirmationInput) error {
	activity.GetLogger(ctx).Info("Confirmation sent (simulated email)",
		"orderId", in.OrderID,
		"flightId", in.FlightID,
		"seats", strings.Join(in.Seats, ", "),
		"confirmationCode", in.ConfirmationCode,
	)
	return nil
}
