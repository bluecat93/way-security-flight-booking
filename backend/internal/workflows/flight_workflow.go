// Package workflows contains the two Temporal workflows of the system:
//
//   - FlightWorkflow: one per flight, owns that flight's seat inventory.
//   - OrderWorkflow:  one per order, runs the whole booking (seats, timer, payment).
//
// A workflow is ordinary Go code that Temporal runs durably: every step is
// recorded, so if the worker crashes, Temporal replays the recorded history on
// another worker and the code continues exactly where it stopped. For that
// replay to work, workflow code must be deterministic: no time.Now(), no
// random numbers, no goroutines, no network or file access. We use the
// workflow.* equivalents and push anything non-deterministic into activities.
package workflows

import (
	"fmt"
	"sort"
	"strings"

	"go.temporal.io/sdk/temporal"
	"go.temporal.io/sdk/workflow"

	"flightbooking/internal/flights"
	"flightbooking/internal/shared"
)

// seatState is what the flight remembers about one seat.
type seatState struct {
	Status  shared.SeatStatus
	OrderID string // which order holds or booked it; "" when available
}

// flightState is the whole seat inventory of one flight.
type flightState struct {
	flight shared.Flight
	order  []string              // every seat ID in display order: 1A, 1B, ... 10F
	seats  map[string]*seatState // seat ID → state
}

// FlightWorkflow owns the seat inventory of one flight. It is an "entity
// workflow": a long-running workflow that represents one thing (a flight)
// and keeps running for as long as that thing exists.
//
// Why this prevents double booking: Temporal runs one workflow's code on a
// single thread, one message at a time. Two orders asking for seat 3C at the
// same moment are handled one after the other, so the second one always sees
// that the first one already took it. No locks or database needed.
//
// It answers three kinds of messages (see shared/names.go):
//   - Update "hold-seats": an order asks to hold seats; gets ok or an error.
//   - Signal "release-seats" / "book-seats": fire-and-forget from an order.
//   - Signal "reset-seats": debug tool, frees every seat (see reset).
//   - Query "get-seats": read the current seat map.
//   - Query "get-order-seats": the seats one order holds.
func FlightWorkflow(ctx workflow.Context, input shared.FlightWorkflowInput) error {
	logger := workflow.GetLogger(ctx)
	state := newFlightState(input.Flight)

	// Query: read-only. Must not change state or block.
	if err := workflow.SetQueryHandler(ctx, shared.QueryGetSeats, func() (shared.FlightSeatsView, error) {
		return state.view(), nil
	}); err != nil {
		return err
	}

	// Query: which seats one order holds here (see the HeldSeats activity).
	if err := workflow.SetQueryHandler(ctx, shared.QueryOrderSeats, func(orderID string) ([]string, error) {
		return state.heldBy(orderID), nil
	}); err != nil {
		return err
	}

	// Update: a request that returns an answer to the caller.
	// The Validator runs first. If it returns an error, the update is
	// "rejected": nothing is written to the workflow's history at all.
	// The handler only runs for valid requests.
	if err := workflow.SetUpdateHandlerWithOptions(ctx, shared.UpdateHoldSeats,
		func(ctx workflow.Context, req shared.HoldSeatsRequest) error {
			// This handler never blocks (no activities, timers or Await).
			// That makes it atomic: nothing else can run in this workflow
			// between checking the seats and marking them held.
			if err := state.hold(req.OrderID, req.SeatIDs); err != nil {
				return err
			}
			logger.Info("Seats held", "orderId", req.OrderID, "seats", req.SeatIDs)
			return nil
		},
		workflow.UpdateHandlerOptions{
			Validator: func(ctx workflow.Context, req shared.HoldSeatsRequest) error {
				return state.validateHold(req)
			},
		},
	); err != nil {
		return err
	}

	// Signals: one-way messages. Each signal name has its own channel; we
	// wait on both channels and handle whichever message arrives next.
	releaseCh := workflow.GetSignalChannel(ctx, shared.SignalReleaseSeats)
	bookCh := workflow.GetSignalChannel(ctx, shared.SignalBookSeats)
	resetCh := workflow.GetSignalChannel(ctx, shared.SignalResetSeats)

	logger.Info("Flight workflow started", "flightId", input.Flight.ID, "seats", len(state.order))

	// Run forever. The flight never "finishes" in this assignment.
	for {
		selector := workflow.NewSelector(ctx)
		selector.AddReceive(releaseCh, func(c workflow.ReceiveChannel, _ bool) {
			var req shared.ReleaseSeatsRequest
			c.Receive(ctx, &req)
			released := state.release(req.OrderID)
			logger.Info("Seats released", "orderId", req.OrderID, "seats", released)
		})
		selector.AddReceive(bookCh, func(c workflow.ReceiveChannel, _ bool) {
			var req shared.BookSeatsRequest
			c.Receive(ctx, &req)
			booked := state.book(req.OrderID)
			logger.Info("Seats booked", "orderId", req.OrderID, "seats", booked)
		})
		selector.AddReceive(resetCh, func(c workflow.ReceiveChannel, _ bool) {
			c.Receive(ctx, nil)
			cleared := state.reset()
			logger.Info("Debug reset: all seats available", "flightId", input.Flight.ID, "ordersCleared", cleared)
			// Tell each order that was holding seats here that they're gone,
			// so it doesn't go on to "confirm" seats it no longer has.
			for _, orderID := range cleared {
				if err := workflow.SignalExternalWorkflow(ctx, shared.OrderWorkflowID(orderID), "",
					shared.SignalOrderCleared, nil).Get(ctx, nil); err != nil {
					logger.Warn("Could not tell order it was cleared", "orderId", orderID, "error", err)
				}
			}
		})
		selector.Select(ctx) // blocks until one signal arrives
	}
}

func newFlightState(f shared.Flight) *flightState {
	s := &flightState{
		flight: f,
		order:  flights.SeatIDs(f),
		seats:  map[string]*seatState{},
	}
	for _, id := range s.order {
		s.seats[id] = &seatState{Status: shared.SeatAvailable}
	}
	return s
}

// validateHold checks the request's shape without looking at who holds what.
// It only reads state, never changes it (a Temporal rule for validators).
func (s *flightState) validateHold(req shared.HoldSeatsRequest) error {
	if req.OrderID == "" {
		return invalidSeat("orderId is required")
	}
	// An empty list is allowed: hold then releases all the order's seats.
	seen := map[string]bool{}
	for _, id := range req.SeatIDs {
		if _, ok := s.seats[id]; !ok {
			return invalidSeat(fmt.Sprintf("seat %q does not exist on flight %s", id, s.flight.ID))
		}
		if seen[id] {
			return invalidSeat(fmt.Sprintf("seat %s is listed twice", id))
		}
		seen[id] = true
	}
	return nil
}

// hold makes the order hold exactly these seats (an empty list releases all
// the seats it holds). All or nothing: if any seat belongs to another order,
// nothing changes and the conflicting seats are returned in a SeatUnavailable
// error.
func (s *flightState) hold(orderID string, seatIDs []string) error {
	var conflicts []string
	for _, id := range seatIDs {
		seat := s.seats[id]
		if seat.Status != shared.SeatAvailable && seat.OrderID != orderID {
			conflicts = append(conflicts, id)
		}
	}
	if len(conflicts) > 0 {
		s.sortSeatIDs(conflicts)
		return temporal.NewApplicationErrorWithOptions(
			fmt.Sprintf("seats %s are no longer available", strings.Join(conflicts, ", ")),
			shared.ErrSeatUnavailable,
			temporal.ApplicationErrorOptions{NonRetryable: true, Details: []any{conflicts}},
		)
	}

	wanted := map[string]bool{}
	for _, id := range seatIDs {
		wanted[id] = true
	}
	// Free the seats this order held before but no longer wants.
	// (We loop over s.order, not the map: Go map order is random, and
	// workflow code should always run the same way on replay.)
	for _, id := range s.order {
		seat := s.seats[id]
		if seat.Status == shared.SeatHeld && seat.OrderID == orderID && !wanted[id] {
			*seat = seatState{Status: shared.SeatAvailable}
		}
	}
	// Hold the requested seats (a seat this order already booked stays booked).
	for _, id := range seatIDs {
		if s.seats[id].Status == shared.SeatAvailable {
			*s.seats[id] = seatState{Status: shared.SeatHeld, OrderID: orderID}
		}
	}
	return nil
}

// release frees every seat the order holds. Booked seats are not touched.
// Releasing for an order that holds nothing is a harmless no-op.
func (s *flightState) release(orderID string) []string {
	var released []string
	for _, id := range s.order {
		seat := s.seats[id]
		if seat.Status == shared.SeatHeld && seat.OrderID == orderID {
			*seat = seatState{Status: shared.SeatAvailable}
			released = append(released, id)
		}
	}
	return released
}

// reset (debug tool) makes every seat available, booked ones included, and
// returns the orders that were holding seats (they are still running and
// need to be told). Booked seats belong to finished orders, so no message.
func (s *flightState) reset() []string {
	var holders []string
	seen := map[string]bool{}
	for _, id := range s.order {
		seat := s.seats[id]
		if seat.Status == shared.SeatHeld && !seen[seat.OrderID] {
			seen[seat.OrderID] = true
			holders = append(holders, seat.OrderID)
		}
		seat.Status, seat.OrderID = shared.SeatAvailable, ""
	}
	return holders
}

// heldBy lists the seats the order holds, in display order.
func (s *flightState) heldBy(orderID string) []string {
	held := []string{}
	for _, id := range s.order {
		if seat := s.seats[id]; seat.Status == shared.SeatHeld && seat.OrderID == orderID {
			held = append(held, id)
		}
	}
	return held
}

// book turns every seat the order holds into a booked seat.
func (s *flightState) book(orderID string) []string {
	var booked []string
	for _, id := range s.order {
		seat := s.seats[id]
		if seat.Status == shared.SeatHeld && seat.OrderID == orderID {
			seat.Status = shared.SeatBooked
			booked = append(booked, id)
		}
	}
	return booked
}

// view builds the query result, in display order.
func (s *flightState) view() shared.FlightSeatsView {
	out := shared.FlightSeatsView{FlightID: s.flight.ID, Seats: make([]shared.SeatView, 0, len(s.order))}
	for _, id := range s.order {
		row, letter, _ := flights.ParseSeatID(s.flight, id)
		seat := s.seats[id]
		out.Seats = append(out.Seats, shared.SeatView{
			SeatID: id, Row: row, Letter: letter, Status: seat.Status, OrderID: seat.OrderID,
		})
	}
	return out
}

// sortSeatIDs puts seat IDs in display order (1A before 1B before 2A before 10A).
func (s *flightState) sortSeatIDs(ids []string) {
	index := map[string]int{}
	for i, id := range s.order {
		index[id] = i
	}
	sort.Slice(ids, func(a, b int) bool { return index[ids[a]] < index[ids[b]] })
}

func invalidSeat(msg string) error {
	return temporal.NewApplicationErrorWithOptions(msg, shared.ErrInvalidSeat,
		temporal.ApplicationErrorOptions{NonRetryable: true})
}
