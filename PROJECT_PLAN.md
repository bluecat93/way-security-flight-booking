# Flight Booking System — Project Plan

> **Read this first if you are an agent.** This file is the single source of truth for the project.
> Section 1–4 apply to everyone. Then do **only your work package** (Section 6) unless told otherwise.
> If you need to change anything in **Section 4 (Contracts)**, stop and ask — other agents depend on it.

---

## 0. Context

- This is a **job-interview home assignment** (Go + Temporal), not a product. Build what the spec asks for, nothing more.
  Ideas for a bigger system go into the README's **"Future work"** section, not into code.
- The project owner is **new to Go and Temporal** and must be able to explain every line in the interview.
  So: simple, idiomatic code; **comments explain *why***; no clever tricks; no unnecessary dependencies.
- Source spec: "Flight Booking System – Temporal Architecture" (PDF). Summary in Section 1.
- Target OS for running it: **Windows** (PowerShell). Commands in docs must work there.

---

## 1. Requirements (from the spec)

### User flow
1. **Create a flight order.**
2. **Select N seats** → seats are held for **15 minutes**.
3. **Review order**: see a live countdown; can change seats → **timer resets to 15 minutes**.
4. **Pay with a 5-digit code.**
5. **Validation** must finish within **10 seconds** per attempt.
   - Success (85%) → charge → order confirmed → confirmation message.
   - Failure (15%) → retry, **3 attempts total** → after 3 failures, order fails with a clear message.
6. **Real-time**: user always sees the seat timer and the order status.

### Business rules (must be implemented with Temporal)
| ID | Rule |
|---|---|
| R1 | Seat inventory management (no double booking) |
| R2 | 15-minute seat hold with automatic release |
| R3 | Timer resets when seats change |
| R4 | 10-second payment validation timeout |
| R5 | 3 payment attempts |
| R6 | 15% simulated payment failure |
| R7 | Real-time order status tracking |
| R8 | Graceful failure handling with user feedback |
| R9 | At least one Temporal workflow implements the **entire order** |
| R10 | Seat inventory handled inside our system (no external service) |

### Architecture (fixed by the spec)
`User → Web App (React) → REST server (Go) → Temporal server → Temporal workers (Go)`

---

## 2. Design decisions (and why)

These answer the open questions in the spec. Each one goes into the README's "Design decisions" section.

| # | Decision | Why |
|---|---|---|
| D1 | **Multiple flights (3), hard-coded** in `flights.json`, embedded in the Go binary. No create/edit/search. | Spec only needs seats on a flight. 3 flights show that inventory is per flight. |
| D2 | **One `FlightWorkflow` per flight** ("entity workflow") owns that flight's seat state. | Temporal processes one handler at a time per workflow → no double booking, no locks, no DB. Durable. Visible in Temporal UI. Option explicitly allowed by spec. |
| D3 | **One `OrderWorkflow` per order** owns the whole order: seats, timer, payment, result. | Satisfies R9. |
| D4 | Seat holds go **Order → activity → Flight (Workflow Update)**. Release/book go **Order → Flight (Signal)**. | Holding needs an answer ("ok" / "seat taken") → Update. Release/book need no answer → a one-way Signal is enough (the order tries each one up to 3 times, since delivery can fail). A workflow can't call another workflow's Update directly, so an activity does it. |
| D5 | The 15-min timer **starts when the order is created** and **resets on every successful seat change**. | Also cleans up abandoned orders that never picked seats. |
| D6 | **Timer stops once payment starts** (payment ends the order either way, so it never restarts). Seats can't be changed during payment. | Payment takes ≤ ~35 s; cancelling mid-payment would be confusing and could charge for released seats. |
| D7 | **"3 retries" = 3 automatic attempts with the same code**, 10 s timeout each. Retries are a loop in the workflow (each activity call has `MaximumAttempts: 1`). | Loop lets the UI show "attempt 2 of 3" live (R7). Alternative (Temporal RetryPolicy with MaximumAttempts 3) is mentioned in README. |
| D8 | A timed-out attempt **counts as a failed attempt**. | Spec: "checks code within 10 seconds". |
| D9 | Invalid code format (not exactly 5 digits) is **rejected immediately** and does **not** use an attempt. | It's input validation, not a payment failure. |
| D10 | After 3 failed attempts the order ends as `FAILED` and releases its seats, with an indicative `failureReason`. *(Changed back after review: an interim version let the user pay again with seats still held; the spec says the order fails.)* | Spec: "After 3 failures, order fails with indicative message". |
| D11 | "Real-time" = **frontend polls** (order every 1 s, seat map every 2 s). Countdown runs locally from `holdExpiresAt`. | Simplest correct solution. SSE/WebSockets → Future work. |
| D12 | No database, no auth, no real payment provider. | Out of scope. Temporal holds all state. |
| D13 | Frontend: **Vite + React + TypeScript**, hand-built seat grid, plain CSS, `react-router-dom`. No UI/seat-map library. | Seat status comes from our backend; a library would fight that. Fewer deps to explain. |
| D14 | REST: Go standard library `net/http` (Go 1.22+ routing). No web framework. | Nothing to explain beyond the stdlib. |
| D15 | **Test hooks via a test config file and magic payment codes** (Section 4.6). | Makes expiry/failure/timeout demonstrable in seconds instead of minutes. |

---

## 3. Repository layout and conventions

```
flight-booking/
├── README.md
├── PROJECT_PLAN.md                  ← this file
├── backend/
│   ├── go.mod                       module: flightbooking
│   ├── cmd/
│   │   ├── server/main.go           REST API process
│   │   └── worker/main.go           Temporal worker process
│   ├── internal/
│   │   ├── shared/                  names, types, IDs, config  (WP0 — everyone imports this)
│   │   │   ├── names.go
│   │   │   ├── types.go
│   │   │   └── config.go
│   │   ├── flights/                 flight catalog
│   │   │   ├── flights.json
│   │   │   └── catalog.go
│   │   ├── workflows/
│   │   │   ├── flight_workflow.go       (WP1)
│   │   │   ├── flight_workflow_test.go
│   │   │   ├── order_workflow.go        (WP3)
│   │   │   └── order_workflow_test.go
│   │   ├── activities/              (WP2)
│   │   │   ├── activities.go
│   │   │   ├── payment.go
│   │   │   ├── seats.go
│   │   │   ├── confirmation.go
│   │   │   └── *_test.go
│   │   └── api/                     (WP4)
│   │       ├── router.go
│   │       ├── handlers.go
│   │       ├── errors.go
│   │       └── handlers_test.go
│   └── integration/                 (WP6) end-to-end API tests, build tag `integration`
│       └── booking_test.go
└── frontend/                        (WP5) Vite + React + TS
    ├── package.json
    ├── vite.config.ts               proxy /api → http://localhost:8080
    └── src/
        ├── api/                     client.ts, types.ts (mirror of Section 4.4)
        ├── hooks/                   usePolling.ts, useCountdown.ts
        ├── components/              SeatMap, CountdownTimer, OrderSummary, PaymentForm, StatusBanner
        ├── pages/                   FlightsPage, OrderPage
        └── main.tsx, App.tsx
```

### Conventions for all agents
- **Only edit files your work package owns.** Need a change elsewhere → write it down in your hand-off notes.
- Go: run `gofmt`, `go vet ./...`, `go test ./...` before finishing. Go ≥ 1.22.
- Every exported Go type/function has a one-line doc comment. Every Temporal concept gets a short comment the first time it appears in a file (e.g. `// Signal: a one-way message into a running workflow.`).
- Workflow code must be **deterministic**: no `time.Now()`, `rand`, goroutines, `time.Sleep`, network or file I/O inside workflows. Use `workflow.Now`, `workflow.Go`, `workflow.Sleep`/timers, and activities.
- **Allowed dependencies only:**
  - Go: `go.temporal.io/sdk` (+ its `testsuite`, `mocks`), `github.com/google/uuid`, `github.com/stretchr/testify`.
  - Frontend: `react`, `react-dom`, `react-router-dom`, `vite`, `typescript`, `vitest`, `@testing-library/react`, `@testing-library/jest-dom`, `jsdom`.
  - Anything else → ask first.
- Logs: use Temporal's logger in workflows/activities (`workflow.GetLogger`, `activity.GetLogger`), `log/slog` elsewhere.

---

## 4. Contracts (do not change without approval)

### 4.1 Ports and processes
| Process | Command | Port |
|---|---|---|
| Temporal dev server | `temporal server start-dev --db-filename temporal.db` | 7233 (gRPC), **8233 (Web UI)** |
| Worker | `go run ./cmd/worker` (in `backend/`) | — |
| REST API | `go run ./cmd/server` (in `backend/`) | **8080** |
| Frontend | `npm run dev` (in `frontend/`) | **5173**, proxies `/api` → 8080 |

### 4.2 Temporal names (`internal/shared/names.go`)
```go
const TaskQueue = "flight-booking"

// Workflow IDs
func FlightWorkflowID(flightID string) string { return "flight-" + flightID }
func OrderWorkflowID(orderID string) string   { return "order-" + orderID }

// Workflow type names = Go function names: FlightWorkflow, OrderWorkflow

// FlightWorkflow
const (
    UpdateHoldSeats   = "hold-seats"    // Update: set this order's held seats (replace) → ok / SeatUnavailable
    SignalReleaseSeats = "release-seats" // Signal: release all seats held by an order
    SignalBookSeats    = "book-seats"    // Signal: turn an order's held seats into booked
    QueryGetSeats      = "get-seats"     // Query: current seat map
)

// OrderWorkflow
const (
    UpdateSetSeats      = "set-seats"      // Update: user's seat selection (replace)
    UpdateSubmitPayment = "submit-payment" // Update: start payment with a 5-digit code
    QueryGetOrder       = "get-order"      // Query: current order view
)
```

### 4.3 Shared Go types (`internal/shared/types.go`)
```go
type SeatStatus string
const (
    SeatAvailable SeatStatus = "available"
    SeatHeld      SeatStatus = "held"
    SeatBooked    SeatStatus = "booked"
)

type OrderStatus string
const (
    OrderCreated        OrderStatus = "CREATED"         // no seats yet, timer running
    OrderSeatsHeld      OrderStatus = "SEATS_HELD"      // seats held, timer running
    OrderPaymentPending OrderStatus = "PAYMENT_PENDING" // paying, timer stopped
    OrderConfirmed      OrderStatus = "CONFIRMED"       // terminal
    OrderFailed         OrderStatus = "FAILED"          // terminal, seats released
    OrderExpired        OrderStatus = "EXPIRED"         // terminal, seats released
)

// --- Flight catalog ---
type Flight struct {
    ID            string    `json:"id"`            // e.g. "FB101"
    From          string    `json:"from"`          // "TLV"
    To            string    `json:"to"`            // "LHR"
    DepartureTime time.Time `json:"departureTime"`
    Aircraft      string    `json:"aircraft"`      // display only
    Rows          int       `json:"rows"`          // e.g. 10
    SeatLetters   []string  `json:"seatLetters"`   // e.g. ["A","B","C","D","E","F"]
    AisleAfter    []string  `json:"aisleAfter"`    // e.g. ["C"] → aisle between C and D (UI only)
}
// Seat IDs are "<row><letter>", e.g. "1A", "10F".

// --- FlightWorkflow ---
type FlightWorkflowInput struct { Flight Flight `json:"flight"` }

type HoldSeatsRequest struct {
    OrderID string   `json:"orderId"`
    SeatIDs []string `json:"seatIds"` // full desired set for this order (replaces previous)
}
type ReleaseSeatsRequest struct { OrderID string `json:"orderId"` }
type BookSeatsRequest    struct { OrderID string `json:"orderId"` }

type SeatView struct {
    SeatID string     `json:"seatId"`
    Row    int        `json:"row"`
    Letter string     `json:"letter"`
    Status SeatStatus `json:"status"`
    OrderID string    `json:"-"` // internal only; never sent to the browser
}
type FlightSeatsView struct {
    FlightID string     `json:"flightId"`
    Seats    []SeatView `json:"seats"` // sorted by row, then letter order
}

// --- OrderWorkflow ---
type OrderWorkflowInput struct {
    OrderID      string        `json:"orderId"`
    FlightID     string        `json:"flightId"`
    HoldDuration time.Duration `json:"holdDuration"` // from HOLD_DURATION env (server side); 0 → DefaultHoldDuration
}
type SetSeatsRequest      struct { SeatIDs []string `json:"seats"` }
type SubmitPaymentRequest struct { Code string `json:"code"` }

type PaymentView struct {
    Attempts    int    `json:"attempts"`    // attempts started so far (0..3)
    MaxAttempts int    `json:"maxAttempts"` // always 3
    LastError   string `json:"lastError,omitempty"`
}
type OrderView struct {
    OrderID          string      `json:"orderId"`
    FlightID         string      `json:"flightId"`
    Status           OrderStatus `json:"status"`
    Seats            []string    `json:"seats"`
    HoldExpiresAt    *time.Time  `json:"holdExpiresAt"`    // nil while paying (timer stopped) or when terminal
    Payment          PaymentView `json:"payment"`
    FailureReason    string      `json:"failureReason,omitempty"`
    ConfirmationCode string      `json:"confirmationCode,omitempty"`
    CreatedAt        time.Time   `json:"createdAt"`
    UpdatedAt        time.Time   `json:"updatedAt"`
}

// --- Activities ---
type HoldSeatsActivityInput struct {
    FlightID string   `json:"flightId"`
    OrderID  string   `json:"orderId"`
    SeatIDs  []string `json:"seatIds"`
}
type ProcessPaymentInput struct {
    OrderID string `json:"orderId"`
    Code    string `json:"code"`
    Attempt int    `json:"attempt"`
}
type SendConfirmationInput struct {
    OrderID          string   `json:"orderId"`
    FlightID         string   `json:"flightId"`
    Seats            []string `json:"seats"`
    ConfirmationCode string   `json:"confirmationCode"`
}
```

**Error types** (Temporal `ApplicationError` type strings, also in `types.go`):
```go
const (
    ErrSeatUnavailable    = "SeatUnavailable"    // details: []string conflicting seat IDs
    ErrInvalidSeat        = "InvalidSeat"        // seat ID not on this flight / duplicate seat
    ErrInvalidState       = "InvalidState"       // e.g. set-seats while paying, or after expiry
    ErrBusy               = "Busy"               // another seat change is still in progress
    ErrInvalidPaymentCode = "InvalidPaymentCode" // not exactly 5 digits
    ErrPaymentDeclined    = "PaymentDeclined"    // simulated 15% failure
)
```

### 4.4 REST API (prefix `/api`, JSON, all times RFC 3339 UTC)

| Method & path | Body | Success | Errors |
|---|---|---|---|
| `GET /api/health` | — | `200 {"status":"ok","temporal":"up","holdDurationSeconds":900,"testPaymentCodes":false}` | `503` with `"status":"unavailable","temporal":"down"` when Temporal can't be reached |
| `GET /api/flights` | — | `200 Flight[]` | — |
| `GET /api/flights/{flightId}/seats` | — | `200 FlightSeatsView` | 404 `FLIGHT_NOT_FOUND` |
| `POST /api/orders` | `{"flightId":"FB101"}` | `201 OrderView` | 400 `VALIDATION_ERROR`, 404 `FLIGHT_NOT_FOUND` |
| `GET /api/orders/{orderId}` | — | `200 OrderView` | 404 `ORDER_NOT_FOUND` |
| `PUT /api/orders/{orderId}/seats` | `{"seats":["1A","1B"]}` (`[]` releases all seats) | `200 OrderView` | 400 `INVALID_SEAT`, 404, 409 `SEAT_UNAVAILABLE` / `INVALID_STATE` / `BUSY` |
| `POST /api/orders/{orderId}/payment` | `{"code":"12345"}` | `202 OrderView` (status `PAYMENT_PENDING`) | 400 `INVALID_PAYMENT_CODE`, 404, 409 `INVALID_STATE` / `BUSY` |

**Server time:** responses are sent as-is (no wrapper object). Every response carries the HTTP header **`X-Server-Time`** (RFC 3339). The frontend uses it to correct clock skew for the countdown.

**Error body (all errors):**
```json
{ "error": { "code": "SEAT_UNAVAILABLE", "message": "Seats 1A, 1B are no longer available", "details": { "seats": ["1A","1B"] } } }
```
Mapping Temporal error type → HTTP: `SeatUnavailable`→409 `SEAT_UNAVAILABLE`, `InvalidSeat`→400 `INVALID_SEAT`, `InvalidState`→409 `INVALID_STATE`, `Busy`→409 `BUSY`, `InvalidPaymentCode`→400 `INVALID_PAYMENT_CODE`, workflow not found→404, anything else→500 `INTERNAL`.

### 4.5 Flight catalog (`flights.json`)
3 flights, e.g. `FB101 TLV→LHR`, `FB202 TLV→JFK`, `FB303 TLV→CDG`; each 10 rows × `A–F`, `aisleAfter: ["C"]`. Departure times a few weeks in the future (fixed dates are fine).

### 4.6 Configuration and test hooks (`internal/shared/config.go`, read from a config file)

Settings come only from a JSON config file, read by the worker and the server at start-up:
`backend/config.json` (the assignment's values; used by default), `backend/config.test.json`
(20 s hold, test codes on; for the integration, smoke and durability tests), or the file given
with `-config <file>`. A setting the file leaves out keeps the default below.

| Setting | Default | Used by | Purpose |
|---|---|---|---|
| `TEMPORAL_ADDRESS` | `localhost:7233` | server, worker | Temporal server |
| `API_PORT` | `8080` | server | REST port |
| `HOLD_DURATION` | `15m` | server (passes it into the workflow, see note) | Seat hold length |
| `PAYMENT_FAILURE_RATE` | `0.15` | worker | Probability an attempt is declined |
| `PAYMENT_MIN_DELAY` / `PAYMENT_MAX_DELAY` | `500ms` / `3s` | worker | Simulated processing time |
| `PAYMENT_TEST_CODES` | `false` | worker, server | Turns on the magic payment codes below (server: reports it in `/api/health` for the UI hint) |

**Note on `HOLD_DURATION`:** workflows must not read files or other outside settings (that would break deterministic replay). So the **REST server** reads it and passes it in via `OrderWorkflowInput.HoldDuration` (Section 4.3). Zero means `DefaultHoldDuration`.

**Magic payment codes** (worker, for demos and QA; only when `PAYMENT_TEST_CODES` is `"true"`):
| Code | Behaviour |
|---|---|
| `00000` | Always declined → shows 3 failed attempts → `FAILED` |
| `99999` | Always sleeps 15 s → every attempt times out at 10 s → `FAILED` |
| `11111` | Always succeeds |
| anything else (5 digits) | 15% random decline, random delay |

### 4.7 Timing constants (`shared`)
```go
const (
    DefaultHoldDuration     = 15 * time.Minute
    PaymentAttemptTimeout   = 10 * time.Second // ScheduleToClose + StartToClose timeout of ProcessPayment
    MaxPaymentAttempts      = 3
    PaymentRetryDelay       = 1 * time.Second  // pause between attempts (workflow.Sleep)
)
```

---

## 5. How it works (detailed design)

### 5.1 FlightWorkflow (one per flight, runs forever)
- **Started by the REST server on startup**, once per flight in the catalog, with `WorkflowIDConflictPolicy: USE_EXISTING` → safe to run on every startup.
- **State:** `map[seatID]seat{status, orderID}`; initialised from the catalog (all available).
- **Update `hold-seats` (HoldSeatsRequest → error):**
  - *Validator* (runs before anything is recorded): every seat ID exists on this flight, no duplicates → else `InvalidSeat`. An empty list is allowed: it releases all the order's held seats (the order then goes back to `CREATED`).
  - *Handler* (must **not** block/await — that keeps it atomic):
    1. Find conflicts: requested seats that are `held`/`booked` by **another** order. If any → return `SeatUnavailable` with the list. **Change nothing.**
    2. Release this order's held seats that are **not** in the new list.
    3. Mark the requested seats `held` by this order.
- **Signal `release-seats`:** every seat `held` by that order → `available`. (Booked seats untouched.)
- **Signal `book-seats`:** every seat `held` by that order → `booked`.
- **Query `get-seats`:** returns `FlightSeatsView` (sorted).
- Main body: `workflow.Await` forever. Stretch goal: `ContinueAsNew` with current state when `workflow.GetInfo(ctx).GetContinueAsNewSuggested()` is true (keeps history small).

### 5.2 OrderWorkflow (one per order)
```
init: status=CREATED, deadline = now + HoldDuration, busy=false, changed=false
register Query  get-order       → OrderView
register Update set-seats
    validator: status ∈ {CREATED, SEATS_HELD} else InvalidState; !busy else Busy; len(seats) ≥ 1 else InvalidSeat
    handler:   busy=true
               err = ExecuteActivity(HoldSeats, {flightID, orderID, seats})   // see 5.3
               busy=false
               if err → return the ApplicationError (SeatUnavailable / InvalidSeat) unchanged
               if status is no longer CREATED/SEATS_HELD (expired meanwhile) → return InvalidState
               seats=…, status=SEATS_HELD, deadline=now+HoldDuration, changed=true
               return OrderView
register Update submit-payment
    validator: status == SEATS_HELD else InvalidState; !busy else Busy; code matches ^\d{5}$ else InvalidPaymentCode
    handler:   code=…, status=PAYMENT_PENDING, holdExpiresAt=nil, return OrderView   (does NOT wait for payment)

LOOP (hold phase):
    ok = AwaitWithTimeout(deadline - now, cond: changed || status==PAYMENT_PENDING)
    if status == PAYMENT_PENDING → go to PAYMENT
    if changed → changed=false; continue          // timer reset
    if timed out:
        if busy → Await(!busy); continue            // a seat change is finishing; re-check deadline
        status=EXPIRED, failureReason="Seat hold expired after 15 minutes"
        → RELEASE and END

PAYMENT:
    for attempt := 1..3:
        payment.attempts = attempt
        err = ExecuteActivity(ProcessPayment, ScheduleToCloseTimeout=10s, StartToCloseTimeout=10s, RetryPolicy{MaximumAttempts:1})
        if err == nil → SUCCESS
        payment.lastError = "Attempt N: declined" | "Attempt N: timed out after 10s"
        if attempt < 3 → workflow.Sleep(PaymentRetryDelay)
    status=FAILED, failureReason="Payment failed after 3 attempts: <lastError>"
    → RELEASE and END

SUCCESS:
    SignalExternalWorkflow(flight, book-seats, {orderID}).Get()
    confirmationCode = "FB-" + upper(first 6 chars of orderID without dashes)
    ExecuteActivity(SendConfirmation)      // logs a "confirmation email"; normal retry policy
    status=CONFIRMED → END

RELEASE: SignalExternalWorkflow(flight, release-seats, {orderID}).Get()
END:     Await(workflow.AllHandlersFinished(ctx)); return final OrderView
```
- Every state change updates `UpdatedAt = workflow.Now(ctx)`.
- `HoldExpiresAt` is set only in `CREATED`/`SEATS_HELD`; `nil` otherwise.
- Queries keep working after the workflow completes (as long as a worker is running) → finished orders stay viewable.

### 5.3 Activities (`internal/activities`)
```go
type Activities struct {
    Client  client.Client      // used by HoldSeats to call the flight workflow's Update
    Payment PaymentConfig      // failure rate, delays (from env, worker side)
}
func (a *Activities) HoldSeats(ctx, HoldSeatsActivityInput) error
func (a *Activities) ProcessPayment(ctx, ProcessPaymentInput) error
func (a *Activities) SendConfirmation(ctx, SendConfirmationInput) error
```
- **HoldSeats:** `Client.UpdateWorkflow(... WorkflowID: FlightWorkflowID, UpdateName: hold-seats, WaitForStage: Completed)` then `handle.Get`. `SeatUnavailable`/`InvalidSeat` → return as **non-retryable** `ApplicationError` (keep type + details). Activity options in the order workflow: `StartToCloseTimeout 10s`, `RetryPolicy{MaximumAttempts: 3, NonRetryableErrorTypes: [SeatUnavailable, InvalidSeat]}`.
- **ProcessPayment:** magic codes (4.6) → else random delay in `[min,max]` (respect `ctx.Done()`), then decline with probability `FailureRate` → `ApplicationError` type `PaymentDeclined`. Log attempt number.
- **SendConfirmation:** just logs a nicely formatted "email". (Simulated; real email → Future work.)

### 5.4 REST server (`cmd/server`, `internal/api`)
- On startup: connect to Temporal, load catalog, start all FlightWorkflows (USE_EXISTING).
- `POST /api/orders`: check flight exists, `orderID = uuid`, `ExecuteWorkflow(OrderWorkflow, ID: order-<id>, TaskQueue)`, then immediately query `get-order` (retry the query briefly for up to ~2 s if the worker hasn't picked it up yet) → 201.
- `GET /api/orders/{id}`: `QueryWorkflow(order-<id>, get-order)`.
- `PUT …/seats`, `POST …/payment`: `UpdateWorkflow(..., WaitForStage: Completed)` → map errors per 4.4.
- `GET /api/flights/{id}/seats`: `QueryWorkflow(flight-<id>, get-seats)`.
- Middleware: `X-Server-Time` header, request logging (`slog`), JSON content type. CORS not needed (Vite proxy) but allow `localhost:5173` anyway for convenience.
- Handlers depend on a small interface around the Temporal client so tests can use `go.temporal.io/sdk/mocks.Client`.

### 5.5 Frontend
- **FlightsPage (`/`)**: list of flights (route, time, aircraft) → "Book" → `POST /api/orders` → navigate to `/orders/:orderId`.
- **OrderPage (`/orders/:orderId`)** — refresh-safe (all state comes from the server):
  - Polls `GET /api/orders/:id` every 1 s until a terminal status; polls seats every 2 s for as long as the page is open (the flight's seats still change after the order is finished).
  - **SeatMap:** grid rows 1..N, letters with aisle gap. Seat colours: available / **my selection (draft)** / held by me / held by others / booked. Clicking edits a *local draft*; button **"Hold these seats"** / **"Update seats"** / **"Release all seats"** (everything unselected) → `PUT seats`. Disabled while paying/terminal.
  - **CountdownTimer:** `mm:ss` from `holdExpiresAt` corrected by `X-Server-Time`; ticks every 250 ms; turns red under 1 min; shows "Stopped" during payment.
  - **OrderSummary:** flight, seats, status badge.
  - **PaymentForm:** 5-digit input (digits only, client-side check), "Pay" → `POST payment`. Shows "Processing… attempt N of 3" and last error.
  - **StatusBanner:** clear messages for `CONFIRMED` (with confirmation code), `FAILED` (reason), `EXPIRED`; button "Start a new booking".
  - Errors from the API (409 seat taken etc.) shown inline, seat map refreshed immediately.
- `src/api/types.ts` mirrors 4.3/4.4 exactly.

---

## 6. Work packages

Dependency graph:
```
WP0 (foundation)
 ├─► WP1 FlightWorkflow ─┐
 ├─► WP2 Activities ─────┤
 ├─► WP3 OrderWorkflow ──┼─► WP6 Integration & QA ─► WP7 README & interview prep
 ├─► WP4 Worker + REST ──┤
 └─► WP5 Frontend ───────┘
```
**WP0 runs alone first.** WP1–WP5 can run **in parallel** (each owns separate files). WP6 needs all of them. WP7 last.

Every WP ends with a short **hand-off note** (in the PR/commit message or reply): what was built, how to run its tests, any deviations or open questions.

---

### WP0 — Foundation & contracts
**Owns:** `backend/go.mod`, `backend/internal/shared/*`, `backend/internal/flights/*`, `frontend/` scaffold (Vite template only + `vite.config.ts` proxy + `src/api/types.ts`), root `.gitignore`, empty `README.md` skeleton.
**Tasks**
1. `go mod init flightbooking`; add `go.temporal.io/sdk`, `github.com/google/uuid`, `testify`.
2. Write `shared/names.go`, `types.go`, `config.go` exactly per Section 4. Config loader returns a struct with defaults; parses durations and floats; invalid values → clear error.
3. `flights/flights.json` (3 flights per 4.5) + `catalog.go`: `go:embed`, `All() []Flight`, `Get(id) (Flight, bool)`, `SeatIDs(f Flight) []string`, `IsValidSeat(f, id) bool`.
4. Unit tests: catalog loads, 3 flights, 60 seats each, seat ID helpers, config defaults & overrides.
5. `npm create vite@latest frontend -- --template react-ts`, add `react-router-dom`, proxy config, `src/api/types.ts` mirroring Section 4.
6. Stub `cmd/server/main.go` and `cmd/worker/main.go` that compile (print "not implemented").

**Done when:** `go build ./...`, `go test ./...`, `npm run build` all pass; contracts match this document verbatim.

> **✅ WP0 done (2026-12-20). Hand-off notes for WP1–WP5:**
> - Go 1.27, Temporal Go SDK **v1.53.0**, module `flightbooking`. Node 26, Vite 8, React 19, TypeScript 7.
> - Timing constants (4.7) live in `shared/names.go`. Config: `shared.LoadConfig()` / `shared.DefaultConfig()`.
> - Additions beyond the contract (helpers only, nothing changed): `OrderStatus.IsTerminal()`;
>   in `flights`: `SeatID(row, letter)`, `ParseSeatID(f, id)` (strict: rejects `03A`, `3a`, out-of-range rows).
> - `backend/tools.go` (build tag `tools`) only keeps Temporal/uuid in `go.mod`; delete it once real code imports them.
> - Frontend: template's `oxlint` kept for `npm run lint`. Demo files removed. `src/App.tsx` is a placeholder; `src/index.css` is the template's and WP5 may replace it.
>   Test deps (`vitest`, Testing Library, `jsdom`) are **not installed yet** — WP5 adds them.

---

> **✅ WP1–WP5 done (2026-12-20). Hand-off notes for WP6/WP7:**
> - Backend: 61 Go tests pass (`go test ./...`), incl. 20 workflow tests on Temporal's time-skipping test env.
> - Frontend: 19 Vitest tests pass (`npm test`); `npm run build` and `npm run lint` clean.
> - Verified live against `temporal server start-dev`: `scripts/smoke-test.ps1` (22 checks, incl. a 5-way race
>   for one seat → exactly one winner, expiry, `00000`, invalid input) all pass; `99999` times out at 10 s per
>   attempt (fails at ~32 s). Browser flows checked: book → hold → pay → confirmed; `00000` → failed.
> - Deviations from the plan: `X-Server-Time` is stamped when the response is **sent** (more accurate countdown);
>   `usePolling` takes an optional `keepGoing` callback; seat look logic lives in `components/seatLook.ts`;
>   payment form shows test-code hints; no ContinueAsNew in FlightWorkflow (left as future work).
> - **WP6 and WP7 done (2026-12-20):** `backend/integration` (9 tests), `scripts/durability-test.ps1`,
>   manual checklist results in `QA.md` (M14 not run: it would stop the shared Temporal server), full `README.md`.

### WP1 — FlightWorkflow (seat inventory)
**Owns:** `internal/workflows/flight_workflow.go`, `flight_workflow_test.go`.
**Tasks:** implement Section 5.1.
**Tests** (`testsuite.WorkflowTestSuite`, use `env.RegisterDelayedCallback` + `env.UpdateWorkflow` / `env.SignalWorkflow` / `env.QueryWorkflow`):
- all seats available at start; query sorted correctly
- hold seats → held; query shows them
- second order holding an already-held seat → `SeatUnavailable` with exact conflicting seats, **no partial change**
- same order re-holding a different set → old seats released, new held
- re-holding a subset / superset of own seats works
- invalid seat ID / duplicates → rejected by validator (`InvalidSeat`); an empty list releases the order's seats
- release → seats available again; release for unknown order is a no-op
- book → held seats become booked; booked seats can't be held by anyone
- release after book does not un-book
**Done when:** all tests pass; handler has no blocking calls; comments explain entity workflow + update vs signal.

---

### WP2 — Activities
**Owns:** `internal/activities/*`.
**Tasks:** implement Section 5.3.
**Tests** (`testsuite.TestActivityEnvironment`):
- ProcessPayment: `11111` succeeds; `00000` → `PaymentDeclined`; `99999` respects context cancellation/timeout; failure rate 0 → always succeeds, 1 → always declines (inject config; make randomness injectable, e.g. a `rand.Rand` field or `func() float64`)
- delay stays within `[min,max]` (use tiny durations in tests)
- HoldSeats: with `mocks.Client` — success; `SeatUnavailable` from update → non-retryable error with same type and details
- SendConfirmation: returns nil, logs
**Done when:** tests pass; no real sleeps longer than a few ms in tests.

---

### WP3 — OrderWorkflow
**Owns:** `internal/workflows/order_workflow.go`, `order_workflow_test.go`.
**Tasks:** implement Section 5.2. Use activity *method* references on `(*activities.Activities)(nil)` or string names — agree with WP2 on registration: **register the struct with `worker.RegisterActivity(&activities.Activities{...})`; call by method value `a.HoldSeats` where `var a *activities.Activities`.**
**Tests** (`WorkflowTestSuite`; mock activities with `env.OnActivity`; mock external signals with `env.OnSignalExternalWorkflow`; time is skipped automatically):
- query right after start → `CREATED`, `holdExpiresAt = start + HoldDuration`
- set-seats ok → `SEATS_HELD`, deadline reset; seat change at minute 10 pushes expiry to minute 25 (R3)
- no action for HoldDuration → `EXPIRED`, `release-seats` signalled (R2)
- set-seats with `SeatUnavailable` from activity → update fails with same type; state unchanged
- set-seats / payment in wrong state → `InvalidState`; empty seats → all released, back to `CREATED`; bad code (`1234`, `abcde`, `123456`) → `InvalidPaymentCode`, attempts stay 0 (D9)
- payment success on attempt 1 → `CONFIRMED`, `book-seats` signalled, confirmation activity called, code format `FB-XXXXXX`
- fail, fail, succeed → `CONFIRMED`, attempts=3
- fail ×3 → `FAILED`, `release-seats` signalled, reason mentions 3 attempts (R5, R8)
- timeout errors count as failures (D8)
- timer stops during payment: payment starting at minute 14:59 and taking 30 s does **not** expire (D6)
- expiry while a seat change is in flight waits for it, then re-evaluates
- workflow ends only after all handlers finished
**Done when:** all tests pass; code reads top-to-bottom like Section 5.2; comments explain Await/AwaitWithTimeout, update validators, determinism.

---

### WP4 — Worker process + REST server
**Owns:** `cmd/worker/main.go`, `cmd/server/main.go`, `internal/api/*`.
**Tasks**
1. **Worker:** load config, dial Temporal, create `worker.New(c, TaskQueue, …)`, register `FlightWorkflow`, `OrderWorkflow`, `&activities.Activities{Client: c, Payment: …}`; graceful shutdown on Ctrl+C.
2. **Server:** Section 5.4 and API table 4.4, exact status codes and error bodies. Graceful shutdown.
3. Temporal client wrapped behind an interface for tests.
**Tests** (`httptest` + `mocks.Client`):
- each endpoint happy path (status code + JSON shape)
- error mapping table: every Temporal error type → correct HTTP code/body
- 404 for unknown flight / order (workflow not found)
- `X-Server-Time` header present
- bad JSON / missing fields → 400 `VALIDATION_ERROR`
**Done when:** tests pass; with Temporal + worker + server running, `curl`/`Invoke-RestMethod` calls in the README work.
*(WP4 can compile against WP1–WP3 function names before they're finished: the names are fixed in Section 4.)*

---

### WP5 — Frontend
**Owns:** everything under `frontend/src` except `api/types.ts` (WP0; may extend, not change).
**Tasks:** implement Section 5.5. Keep it clean and readable; plain CSS (one `App.css` + per-component CSS files is fine). Accessible: seats are `<button>`s with `aria-label` ("Seat 3C, available"), colour + text/legend (not colour only).
**Tests** (`vitest` + Testing Library), small set:
- `useCountdown`: formats `mm:ss`, handles skew, hits 0 and stops
- SeatMap: renders 10×6 with aisle, statuses map to classes, clicking toggles draft, booked seats not clickable
- PaymentForm: rejects non-5-digit input client-side, disables while pending
- API client: maps error body to a typed error
**Until WP4 is ready:** develop against the contract; a temporary in-memory fake API is allowed **behind `VITE_FAKE_API=1`** only, and must be removed or kept out of the default path before WP6.
**Done when:** `npm run build`, `npm test` pass; full flow works against the real backend.

---

### WP6 — Integration & QA
**Owns:** `backend/integration/*`, `QA.md` (test results), small fixes coordinated with owners.
**Tasks**
1. Run the whole stack (4 terminals, Section 4.1). Fix integration bugs (or hand them back to the owner WP).
2. **Automated API end-to-end tests** (`//go:build integration`, run with `go test -tags integration ./integration/...`, assume the stack is running with `-config config.test.json`):
   - happy path with code `11111` → `CONFIRMED`, seats show `booked`
   - two orders race for the same seat (parallel requests) → exactly one wins, other gets 409
   - seat change frees old seats for others
   - expiry after 20 s → `EXPIRED`, seats available again
   - code `00000` → `FAILED`, attempts 3, seats released
   - code `99999` → `FAILED` after ~32 s with "timed out" message
   - invalid code → 400, attempts 0
   - set-seats after confirmation → 409 `INVALID_STATE`
3. Run the **manual QA checklist** (Section 7.3) in the browser and record results in `QA.md`.
4. Durability check: kill the worker during a seat hold and during payment, restart it, confirm the order continues correctly (this is Temporal's main selling point — good interview demo).
**Done when:** all automated tests green, every checklist row has Pass/Fail + notes, no open Fail.

---

### WP7 — README & interview prep
**Owns:** `README.md`.
**Sections:**
1. What it is (2–3 lines) + architecture diagram (ASCII or Mermaid) incl. FlightWorkflow/OrderWorkflow.
2. **Prerequisites** (Go, Temporal CLI, Node) with `winget` commands.
3. **How to run** (4 terminals) + URLs (app 5173, Temporal UI 8233).
4. **How to test** (unit, frontend, integration) + config files and magic codes.
5. **Design decisions** (table D1–D15, short).
6. **Spec interpretations** (the open questions and what we chose: retries, timeout counts, timer during payment, timer start, terminal states).
7. **Temporal concepts used** — where each appears (workflow, activity, signal, update, query, timer/AwaitWithTimeout, retry policy, entity workflow, SignalExternalWorkflow).
8. **Known limitations.**
9. **Future work / larger-scope spec** (see Section 8).
10. **Demo script** (Section 7.4).

---

## 7. QA plan

### 7.1 Test levels
| Level | Tool | Owner | Runs |
|---|---|---|---|
| Unit — workflows (time-skipping) | Temporal `testsuite` | WP1, WP3 | `go test ./...` |
| Unit — activities | `TestActivityEnvironment` | WP2 | `go test ./...` |
| Unit — HTTP handlers | `httptest` + `mocks.Client` | WP4 | `go test ./...` |
| Unit — frontend | Vitest + Testing Library | WP5 | `npm test` |
| API end-to-end (real stack) | Go, `integration` tag | WP6 | `go test -tags integration ./integration/...` |
| Manual browser QA | checklist 7.3 | WP6 | by hand, results in `QA.md` |
| Durability | kill/restart worker | WP6 | by hand |

### 7.2 Requirement → test traceability
| Rule | Unit test | Integration test | Manual |
|---|---|---|---|
| R1 no double booking | WP1 conflict tests | race test | M3 |
| R2 auto-release at 15 min | WP3 expiry | expiry test | M5 |
| R3 timer reset | WP3 minute-10 test | seat change test | M4 |
| R4 10 s timeout | WP3 timeout-as-failure, WP2 `99999` | `99999` test | M8 |
| R5 3 attempts | WP3 fail×3, fail-fail-ok | `00000` test | M7 |
| R6 15% failure | WP2 rate 0/1 | — (statistical, optional 100-run script) | M6 |
| R7 real-time status | WP5 countdown | — | M2, M6 |
| R8 graceful failures | WP3 reasons, WP4 error mapping | invalid code, wrong state | M7–M10 |
| R9 order = one workflow | WP3 | all | Temporal UI check M11 |
| R10 internal inventory | WP1 | race test | — |

### 7.3 Manual QA checklist
<!-- Runs with the normal settings (15-minute hold). A shorter hold can be used to see expiry sooner: start the
     worker and server with `-config config.local.json` (README "Settings"). -->
| # | Scenario | Expected |
|---|---|---|
| M1 | Open app, list flights, book FB101 | Order page opens, status `CREATED`, timer running |
| M2 | Select 2 seats, "Hold" | Seats shown as mine, timer reset to full |
| M3 | Second browser (incognito), same flight, try same seat | Error "seat unavailable", seat shown as taken; first user unaffected |
| M4 | Change seats in browser 1 | Timer resets; old seat becomes free in browser 2 within ~2 s |
| M5 | Wait until timer hits 0 | Status `EXPIRED`, clear message, seats free for others |
| M6 | New order, pay with a normal code (repeat ~5×) | Mostly `CONFIRMED` with code; attempt counter visible |
| M7 | Pay with `00000` | Attempts 1→2→3 visible, then `FAILED` + reason, seats released |
| M8 | Pay with `99999` | Each attempt ~10 s, "timed out" message, then `FAILED` |
| M9 | Pay with `123`, `abcde` | Rejected instantly, attempts stay 0 |
| M10 | Refresh page mid-flow / open order URL in new tab | Same state, timer correct |
| M11 | Temporal UI (localhost:8233) | One `order-…` workflow per order, `flight-…` workflows; history shows timers, updates, activities, signals |
| M12 | Kill worker during hold, wait, restart | Timer and order continue; expiry still happens |
| M13 | Kill worker during payment, restart | Payment continues/retries; final state correct |
| M14 | Stop Temporal server, use app | API returns clean 5xx error, UI shows friendly message (no crash) |
| M15 | Click seats rapidly / double-click Pay | No duplicate payments; `BUSY`/`INVALID_STATE` handled gracefully |

### 7.4 Interview demo script (~5 min)
1. Show architecture diagram + the two workflows.
2. Book a flight in two browsers → show seat conflict (R1).
3. Change seats → timer resets (R3). Show Temporal UI history.
4. Pay `00000` → 3 attempts and failure (R5, R8). Pay normal code → confirmation.
5. Kill the worker mid-hold, restart → order survives (why Temporal).
6. Point at the README's design decisions and future work.

---

## 8. Future work (README only — do NOT build)
- Real-time push (SSE/WebSockets) instead of polling
- Real payment provider integration with idempotency keys; payment as a separate child workflow
- Persistent read model (Postgres) for flight/order search and history; Temporal visibility/search attributes
- Flight search, dates, prices, seat classes, real aircraft layouts
- User accounts, authentication, booking history, cancellation & refunds
- "Cancel order" action: today, starting a booking on a *different* flight leaves the earlier unfinished
  order holding its seats until its timer runs out. (Same flight → the browser resumes the existing order,
  remembered in localStorage.)
- Per-hold expiry inside FlightWorkflow as a safety net; ContinueAsNew policy tuning
- Rate limiting / max seats per order; anti-griefing
- Real confirmation emails; notifications
- Docker Compose for one-command startup; CI pipeline; deployment
- Observability: metrics, tracing, Temporal Cloud
- Load testing seat contention

---

## 9. Agent brief template

Copy this when handing a work package to an agent:

```
You are working on the Flight Booking System take-home (Go + Temporal + React).
Read PROJECT_PLAN.md sections 0–5 fully, then do ONLY work package <WPn> from section 6.
- Edit only the files your WP owns. Do not change Section 4 contracts; if you think they must change, stop and explain why.
- The project owner is new to Go and Temporal: write simple, commented code (explain WHY, and each Temporal concept the first time it appears).
- Use only the allowed dependencies (Section 3).
- Finish with: all your tests passing, `gofmt`/`go vet` clean (backend) or `npm run build` + `npm test` (frontend),
  and a hand-off note: what you built, how to run the tests, any deviations or open questions.
```
