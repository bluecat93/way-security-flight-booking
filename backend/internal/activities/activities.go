// Package activities contains the Temporal activities of the system.
//
// An activity is a normal Go function for work that can fail or is not
// deterministic: calling other services, waiting on a payment gateway,
// sending email, random numbers. Workflows call activities, and Temporal
// handles their timeouts and retries according to the options the workflow
// sets. Unlike workflow code, activities may do anything.
package activities

import (
	"context"
	"math/rand/v2"
	"time"

	"go.temporal.io/sdk/client"
)

// PaymentConfig controls the simulated payment gateway.
type PaymentConfig struct {
	FailureRate float64       // chance (0..1) that one attempt is declined
	MinDelay    time.Duration // shortest simulated processing time
	MaxDelay    time.Duration // longest simulated processing time
	// TestCodes turns on the magic codes 11111 / 00000 / 99999. When off,
	// every code goes through the normal random simulation.
	TestCodes bool
	// SlowCodeDelay is how long the magic code 99999 "hangs". It must be
	// longer than shared.PaymentAttemptTimeout (10s) so every attempt times
	// out. 0 means 15 seconds. Tests set it lower.
	SlowCodeDelay time.Duration
}

// Activities groups our activities so they can share dependencies.
// The worker registers the whole struct; each exported method becomes an
// activity with the method's name ("HoldSeats", "ProcessPayment", ...).
type Activities struct {
	// Client lets HoldSeats send an Update to a flight's workflow.
	Client client.Client
	// Payment configures the payment simulation.
	Payment PaymentConfig
	// random returns a number in [0,1). nil means math/rand. Tests replace
	// it to make "random" outcomes predictable.
	random func() float64
}

func (a *Activities) rand() float64 {
	if a.random != nil {
		return a.random()
	}
	return rand.Float64()
}

// sleep waits for d, but stops early if the context is cancelled, for
// example because Temporal's timeout for this activity has passed.
func sleep(ctx context.Context, d time.Duration) error {
	timer := time.NewTimer(d)
	defer timer.Stop()
	select {
	case <-timer.C:
		return nil
	case <-ctx.Done():
		return ctx.Err()
	}
}
