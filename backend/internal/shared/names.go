// Package shared holds the names, types and settings that every part of the
// backend agrees on: the REST server, the Temporal worker, the workflows and
// the activities. Keeping them in one place means a typo in a signal name
// becomes a compile error instead of a silent bug.
//
// See PROJECT_PLAN.md, Section 4 ("Contracts"). Do not change these without
// updating the plan, because other packages depend on them.
package shared

import "time"

// TaskQueue is the Temporal task queue our worker listens on.
// A task queue is like a mailbox: the server puts work (workflow and activity
// tasks) in it, and any worker polling the same name picks the work up.
const TaskQueue = "flight-booking"

// FlightWorkflowID returns the Temporal workflow ID for a flight's seat
// inventory workflow. There is exactly one such workflow per flight, so a
// fixed, predictable ID lets anyone find it without a lookup table.
func FlightWorkflowID(flightID string) string { return "flight-" + flightID }

// OrderWorkflowID returns the Temporal workflow ID for one booking order.
func OrderWorkflowID(orderID string) string { return "order-" + orderID }

// Message names for FlightWorkflow (one workflow per flight, owns its seats).
//
// Temporal has three ways to talk to a running workflow:
//   - Update: a request that gets an answer back (success or error).
//   - Signal: a one-way message; the sender does not wait for a result.
//   - Query:  a read-only look at the workflow's current state.
const (
	// UpdateHoldSeats sets the full list of seats an order holds (replacing
	// its previous list). Answers ok, or SeatUnavailable / InvalidSeat.
	UpdateHoldSeats = "hold-seats"
	// SignalReleaseSeats frees every seat held by an order.
	SignalReleaseSeats = "release-seats"
	// SignalBookSeats turns an order's held seats into permanently booked seats.
	SignalBookSeats = "book-seats"
	// QueryGetSeats returns the current seat map.
	QueryGetSeats = "get-seats"
	// QueryOrderSeats returns the seats one order holds (argument: order ID).
	// Used to double-check after an unclear hold-seats failure.
	QueryOrderSeats = "get-order-seats"
	// SignalResetSeats (debug tool) makes every seat available again and
	// tells each order that was holding seats that it has been cleared.
	SignalResetSeats = "reset-seats"
)

// Message names for OrderWorkflow (one workflow per order).
const (
	// UpdateSetSeats is the user's seat selection (replaces the previous one).
	UpdateSetSeats = "set-seats"
	// UpdateSubmitPayment starts payment with a 5-digit code.
	UpdateSubmitPayment = "submit-payment"
	// QueryGetOrder returns the current OrderView.
	QueryGetOrder = "get-order"
	// SignalOrderCleared is sent by a flight during a debug reset: the
	// order's seats are gone, so the order ends as CANCELLED.
	SignalOrderCleared = "order-cleared"
)

// Timing rules from the spec. They are constants, not config settings, because
// they are requirements: changing them should take a reviewed code change.
// (The hold time is also a config setting, so tests don't wait 15 minutes.)
const (
	// DefaultHoldDuration is how long seats stay held without any change.
	DefaultHoldDuration = 15 * time.Minute
	// PaymentAttemptTimeout is the most one payment check may take.
	PaymentAttemptTimeout = 10 * time.Second
	// MaxPaymentAttempts is the total number of payment tries (not 1 + 3).
	MaxPaymentAttempts = 3
	// PaymentRetryDelay is the pause between two payment attempts.
	PaymentRetryDelay = 1 * time.Second
)
