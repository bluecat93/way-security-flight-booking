package activities

import (
	"context"
	"fmt"
	"time"

	"go.temporal.io/sdk/activity"
	"go.temporal.io/sdk/temporal"

	"flightbooking/internal/shared"
)

// Magic payment codes for demos and QA (PROJECT_PLAN.md, Section 4.6).
// They only work when PaymentConfig.TestCodes is on (the config file sets PAYMENT_TEST_CODES to "true").
const (
	CodeAlwaysSucceeds = "11111"
	CodeAlwaysDeclined = "00000"
	CodeAlwaysTimesOut = "99999"
)

const defaultSlowCodeDelay = 15 * time.Second

// ProcessPayment simulates one attempt to validate a payment code and charge
// the user. It is called once per attempt; the order workflow decides
// whether to try again.
//
// The order workflow runs it with a 10-second ScheduleToCloseTimeout and a
// 10-second StartToCloseTimeout, so time spent waiting in the task queue
// counts too. If the attempt takes longer, Temporal gives up on it and
// cancels ctx.
//
// Outcomes (the first three only with test codes turned on):
//   - 11111: always succeeds
//   - 00000: always declined
//   - 99999: hangs longer than 10s, so the attempt times out
//   - any other code: random delay, then declined with probability FailureRate (15%)
func (a *Activities) ProcessPayment(ctx context.Context, in shared.ProcessPaymentInput) error {
	logger := activity.GetLogger(ctx)
	logger.Info("Payment attempt started", "orderId", in.OrderID, "attempt", in.Attempt)

	cfg := a.Payment
	switch {
	case !cfg.TestCodes:
		// Test codes off: every code goes through the simulation below.
	case in.Code == CodeAlwaysSucceeds:
		logger.Info("Payment approved (test code)", "orderId", in.OrderID, "attempt", in.Attempt)
		return nil
	case in.Code == CodeAlwaysDeclined:
		logger.Info("Payment declined (test code)", "orderId", in.OrderID, "attempt", in.Attempt)
		return declined(in.Attempt)
	case in.Code == CodeAlwaysTimesOut:
		delay := cfg.SlowCodeDelay
		if delay == 0 {
			delay = defaultSlowCodeDelay
		}
		if err := sleep(ctx, delay); err != nil {
			return err // Temporal's timeout cancelled us: the attempt timed out
		}
		return declined(in.Attempt) // only reached if no timeout was set
	}

	// Simulated processing time somewhere between MinDelay and MaxDelay.
	delay := cfg.MinDelay + time.Duration(a.rand()*float64(cfg.MaxDelay-cfg.MinDelay))
	if err := sleep(ctx, delay); err != nil {
		return err
	}

	if a.rand() < cfg.FailureRate {
		logger.Info("Payment declined", "orderId", in.OrderID, "attempt", in.Attempt)
		return declined(in.Attempt)
	}
	logger.Info("Payment approved", "orderId", in.OrderID, "attempt", in.Attempt, "took", delay)
	return nil
}

func declined(attempt int) error {
	// NonRetryable: the order workflow runs its own attempt loop (so the UI
	// can show "attempt 2 of 3"); Temporal must not retry on its own.
	return temporal.NewApplicationErrorWithOptions(
		fmt.Sprintf("payment declined on attempt %d", attempt),
		shared.ErrPaymentDeclined,
		temporal.ApplicationErrorOptions{NonRetryable: true},
	)
}
