package shared

import "time"

// SeatStatus is the state of one seat on a flight.
type SeatStatus string

// Possible seat states.
const (
	SeatAvailable SeatStatus = "available"
	SeatHeld      SeatStatus = "held"   // reserved by an order, timer running
	SeatBooked    SeatStatus = "booked" // paid for, permanent
)

// OrderStatus is the stage an order is in.
//
//	CREATED → SEATS_HELD → PAYMENT_PENDING → CONFIRMED
//	   │           │               │
//	   └───────────┴──→ EXPIRED    └──→ FAILED (3 failed payment attempts)
//
// CANCELLED only happens through the debug "reset all flights" tool.
type OrderStatus string

// Possible order states. The last four are terminal (the order is finished).
const (
	OrderCreated        OrderStatus = "CREATED"         // no seats yet, timer running
	OrderSeatsHeld      OrderStatus = "SEATS_HELD"      // seats held, timer running
	OrderPaymentPending OrderStatus = "PAYMENT_PENDING" // paying, timer stopped
	OrderConfirmed      OrderStatus = "CONFIRMED"       // terminal: paid and booked
	OrderExpired        OrderStatus = "EXPIRED"         // terminal: seats released
	OrderFailed         OrderStatus = "FAILED"          // terminal: 3 failed payment attempts, seats released
	OrderCancelled      OrderStatus = "CANCELLED"       // terminal: cleared by a debug reset
)

// IsTerminal reports whether the order is finished and can no longer change.
func (s OrderStatus) IsTerminal() bool {
	return s == OrderConfirmed || s == OrderExpired || s == OrderFailed || s == OrderCancelled
}

// ---------------------------------------------------------------------------
// Flight catalog
// ---------------------------------------------------------------------------

// Flight is one flight from the fixed catalog (flights.json).
// Seat IDs are "<row><letter>", for example "1A" or "10F".
type Flight struct {
	ID            string    `json:"id"`   // e.g. "FB101"
	From          string    `json:"from"` // e.g. "TLV"
	To            string    `json:"to"`   // e.g. "LHR"
	DepartureTime time.Time `json:"departureTime"`
	Aircraft      string    `json:"aircraft"`    // display only
	Rows          int       `json:"rows"`        // e.g. 10
	SeatLetters   []string  `json:"seatLetters"` // e.g. ["A","B","C","D","E","F"]
	AisleAfter    []string  `json:"aisleAfter"`  // e.g. ["C"]: aisle between C and D (UI only)
}

// ---------------------------------------------------------------------------
// FlightWorkflow messages
// ---------------------------------------------------------------------------

// FlightWorkflowInput is the argument FlightWorkflow starts with.
type FlightWorkflowInput struct {
	Flight Flight `json:"flight"`
}

// HoldSeatsRequest asks a flight to hold exactly these seats for an order.
// It replaces whatever the order held before.
type HoldSeatsRequest struct {
	OrderID string   `json:"orderId"`
	SeatIDs []string `json:"seatIds"`
}

// ReleaseSeatsRequest frees every seat an order holds.
type ReleaseSeatsRequest struct {
	OrderID string `json:"orderId"`
}

// BookSeatsRequest turns an order's held seats into booked seats.
type BookSeatsRequest struct {
	OrderID string `json:"orderId"`
}

// SeatView is one seat as returned by the get-seats query.
type SeatView struct {
	SeatID string     `json:"seatId"`
	Row    int        `json:"row"`
	Letter string     `json:"letter"`
	Status SeatStatus `json:"status"`
	// OrderID is the order holding or owning the seat. It is never
	// serialized (json:"-"): not in query results, not to the browser, so
	// users can't see other people's order IDs.
	OrderID string `json:"-"`
}

// FlightSeatsView is the whole seat map of a flight.
type FlightSeatsView struct {
	FlightID string     `json:"flightId"`
	Seats    []SeatView `json:"seats"` // sorted by row, then letter order
}

// ---------------------------------------------------------------------------
// OrderWorkflow messages
// ---------------------------------------------------------------------------

// OrderWorkflowInput is the argument OrderWorkflow starts with.
type OrderWorkflowInput struct {
	OrderID  string `json:"orderId"`
	FlightID string `json:"flightId"`
	// HoldDuration comes from the HOLD_DURATION setting in the config file,
	// read by the REST server. Workflows must not read files or settings
	// themselves (it would break deterministic replay), so it is passed in.
	// 0 means DefaultHoldDuration.
	HoldDuration time.Duration `json:"holdDuration"`
}

// SetSeatsRequest is the user's full seat selection.
type SetSeatsRequest struct {
	SeatIDs []string `json:"seats"`
}

// SubmitPaymentRequest carries the 5-digit payment code.
type SubmitPaymentRequest struct {
	Code string `json:"code"`
}

// PaymentView shows payment progress to the user.
type PaymentView struct {
	Attempts    int    `json:"attempts"`    // attempts started so far (0..3)
	MaxAttempts int    `json:"maxAttempts"` // always MaxPaymentAttempts
	LastError   string `json:"lastError,omitempty"`
}

// OrderView is the order as the user sees it (get-order query and REST API).
type OrderView struct {
	OrderID          string      `json:"orderId"`
	FlightID         string      `json:"flightId"`
	Status           OrderStatus `json:"status"`
	Seats            []string    `json:"seats"`
	HoldExpiresAt    *time.Time  `json:"holdExpiresAt"` // nil while paying or when finished
	Payment          PaymentView `json:"payment"`
	FailureReason    string      `json:"failureReason,omitempty"`
	ConfirmationCode string      `json:"confirmationCode,omitempty"`
	CreatedAt        time.Time   `json:"createdAt"`
	UpdatedAt        time.Time   `json:"updatedAt"`
}

// ---------------------------------------------------------------------------
// Activity inputs
// ---------------------------------------------------------------------------

// HoldSeatsActivityInput is the input of the HoldSeats activity, which
// forwards a hold request from an order to its flight's workflow.
type HoldSeatsActivityInput struct {
	FlightID string   `json:"flightId"`
	OrderID  string   `json:"orderId"`
	SeatIDs  []string `json:"seatIds"`
}

// HeldSeatsInput is the input of the HeldSeats activity: which order on
// which flight.
type HeldSeatsInput struct {
	FlightID string `json:"flightId"`
	OrderID  string `json:"orderId"`
}

// ProcessPaymentInput is the input of one payment attempt.
type ProcessPaymentInput struct {
	OrderID string `json:"orderId"`
	Code    string `json:"code"`
	Attempt int    `json:"attempt"` // 1-based
}

// SendConfirmationInput is the input of the (simulated) confirmation email.
type SendConfirmationInput struct {
	OrderID          string   `json:"orderId"`
	FlightID         string   `json:"flightId"`
	Seats            []string `json:"seats"`
	ConfirmationCode string   `json:"confirmationCode"`
}

// ---------------------------------------------------------------------------
// Error types
// ---------------------------------------------------------------------------

// Error type names used in Temporal ApplicationErrors. Workflows and
// activities return errors with these types; the REST server maps each one
// to an HTTP status code (PROJECT_PLAN.md, Section 4.4).
const (
	ErrSeatUnavailable    = "SeatUnavailable"    // details: []string of conflicting seat IDs
	ErrInvalidSeat        = "InvalidSeat"        // unknown seat, duplicate, or empty selection
	ErrInvalidState       = "InvalidState"       // action not allowed in the order's current status
	ErrBusy               = "Busy"               // another seat change is still in progress
	ErrInvalidPaymentCode = "InvalidPaymentCode" // not exactly 5 digits
	ErrPaymentDeclined    = "PaymentDeclined"    // simulated 15% failure
)
