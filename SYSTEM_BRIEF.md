# System brief: Flight Booking System (Way Security home assignment)

**Purpose of this file.** A single, self-contained description of what the assignment asked for and
how this repository delivers it. It is written so that a reviewer (human or AI agent) can check,
requirement by requirement, whether every criterion is met, and find the code and tests for each
one. Section 8 is the checklist to fill in.

Related files: `README.md` (how to run, design decisions D1–D15), `QA.md` (QA results),
`PROJECT_PLAN.md` (original plan). If this file and the code disagree, the code is the truth.
Please report the disagreement.

---

## 1. The assignment (source of truth)

Source: the PDF "Interviews: Go — Flight Booking System - Temporal Architecture". Quotes below are
taken from it.

### 1.1 Required architecture

`User → Web App → RESTful Server (go) → Temporal Server (temporal server start-dev) → Temporal Workers (go)`

- **Web App**: "Frontend showing real-time seat timer, order status, and booking interface".
- **RESTful Server (go)**: "Go-based APIs for flight management, payment gateway integration, and
  order processing".
- **Temporal Server**: "Orchestrates complex booking workflows with timeouts and state management".
- **Workers (go)**: "Execute specific booking activities and handle business logic".
- **Mandatory**: "At the very least, you should have a temporal workflow that implements the
  entire order".

### 1.2 Detailed user flow (spec numbering)

1. **Create Flight Order**: user starts the booking.
2. **Select N Seats**: seat reservation starts with a **15-minute timer**.
3. **Review Order**: the user sees the **countdown** and can **modify seats**; the timer
   **refreshes on changes**.
4. **Pay with a 5-digit code**: payment code validation.
5. **Code Validation**: the system checks the code **within 10 seconds**.
   - Success (85%): charge the user → order management → **confirmation message**.
   - Failure (15%): "Retry up to 3 times → After 3 failures, order fails with indicative message".
6. **Real-time updates**: the user always sees the seat timer and the order status.

### 1.3 Business rules "implemented by Temporal" (IDs used throughout this file)

| ID | Rule (spec wording) |
|---|---|
| R1 | Seat inventory management (implementation approach left to developer) |
| R2 | 15-minute seat reservation with auto-release |
| R3 | Timer refresh on seat updates |
| R4 | 10-second payment validation timeout |
| R5 | 3 retry attempts for failed payments |
| R6 | 15% payment failure simulation |
| R7 | Real-time status tracking |
| R8 | Graceful failure handling with user feedback |
| R9 | At least one Temporal workflow implements the entire order |
| R10 | Seat inventory handled internally, "not delegated to external microservices". The spec allows entity workflows, in-memory state, a DB, or custom structures. |
| R11 | REST server and workers written in Go; Temporal run with `temporal server start-dev` |

The PDF does not name a frontend technology. React + TypeScript was chosen.

---

## 2. Architecture as built

```
Browser (React + TypeScript, Vite :5173)
   │  HTTP + JSON   (Vite proxies /api → :8080)
   ▼
REST server (Go, net/http, :8080)       stateless: translates HTTP → Temporal calls
   │  Temporal Go SDK client
   ▼
Temporal server (temporal server start-dev --db-filename temporal.db, :7233, Web UI :8233)
   │  task queue "flight-booking"
   ▼
Worker (Go) — one process, registers:
   ├─ OrderWorkflow   one per order   ID order-<uuid>   owns the whole order (R9)
   ├─ FlightWorkflow  one per flight  ID flight-FB101 / FB202 / FB303   seat inventory (R1, R10)
   └─ Activities: HoldSeats, HeldSeats, ProcessPayment, SendConfirmation
```

### 2.1 Parts and responsibilities

| Part | Process | Code | Responsibility |
|---|---|---|---|
| Web app | Vite dev server | `frontend/src/` | Flights page, order page (seat map, countdown, payment form, status banners). Polls the order every 1 s and the seat map every 2 s. Holds no truth of its own. |
| REST server | `go run ./cmd/server [-config file]` | `backend/cmd/server`, `backend/internal/api` | 8 endpoints (Section 4). Starts workflows, sends Updates and Signals, runs Queries, and maps Temporal errors to HTTP codes. On startup it ensures one FlightWorkflow per flight exists (`startup.go`, ID conflict policy `USE_EXISTING`). Stores nothing. |
| Temporal server | `temporal server start-dev --db-filename temporal.db` | — | Durable event history for every workflow, durable timers, task queue, delivery of Updates, Signals and Queries. Data persists in `temporal.db` (git-ignored). |
| Worker | `go run ./cmd/worker [-config file]` | `backend/cmd/worker` | Connects to Temporal and registers the 2 workflows and the activities. Can be killed and restarted safely: state lives in Temporal. |
| OrderWorkflow | (in worker) | `backend/internal/workflows/order_workflow.go` | The whole order: status, seats, 15-min hold timer, payment attempts, confirmation, expiry. |
| FlightWorkflow | (in worker) | `backend/internal/workflows/flight_workflow.go` | Entity workflow: one flight's 60 seats, each `available`, `held` (by order X) or `booked`. Runs forever. |
| Activities | (in worker) | `backend/internal/activities/` | `HoldSeats` (asks the FlightWorkflow via Update), `HeldSeats` (asks the FlightWorkflow which seats an order holds, after an unclear HoldSeats failure), `ProcessPayment` (simulated gateway; test codes only when the config file sets `PAYMENT_TEST_CODES` to `"true"`), `SendConfirmation` (logs a confirmation "email"). |
| Shared | library | `backend/internal/shared/` | Names (task queue, workflow IDs, message names), types (`OrderView`, …), settings from the config file (`config.go`). |
| Flight catalog | library | `backend/internal/flights/flights.json` (embedded) | 3 flights × 10 rows × 6 seats. Read-only, no Temporal needed. |

### 2.2 Messages between workflows

| Message | Kind | From → to | Purpose |
|---|---|---|---|
| `get-order` | Query | REST → OrderWorkflow | Current `OrderView` (read-only) |
| `set-seats` | Update + validator | REST → OrderWorkflow | Replace the seat selection; runs `HoldSeats`; restarts the timer |
| `submit-payment` | Update + validator | REST → OrderWorkflow | Record the 5-digit code; payment then runs in the background (HTTP 202) |
| `get-seats` | Query | REST → FlightWorkflow | Seat map |
| `get-order-seats` | Query | `HeldSeats` activity → FlightWorkflow | Seats one order holds; used to re-check after an unclear `hold-seats` failure so order and flight agree |
| `hold-seats` | Update + validator | `HoldSeats` activity → FlightWorkflow | All-or-nothing hold; answers ok, `SEAT_UNAVAILABLE` (with seat list) or `INVALID_SEAT` |
| `release-seats` | Signal | OrderWorkflow → FlightWorkflow | Free this order's held seats (on expiry or payment failure). Tried up to 3 times |
| `book-seats` | Signal | OrderWorkflow → FlightWorkflow | Held → booked (after successful payment). Tried up to 3 times |
| `reset-seats` | Signal | REST → FlightWorkflow | **Debug tool only**: free every seat |
| `order-cleared` | Signal | FlightWorkflow → OrderWorkflow | **Debug tool only**: the order's seats were wiped; order ends `CANCELLED` |

Why an activity sits between order and flight for holding: a workflow can't call another
workflow's Update directly, and holding needs an answer ("ok" or "taken"). Release and book need no
answer, so one-way Signals are enough; since delivery can fail, the order tries each one up to 3
times (`signalFlight`).

### 2.3 Order lifecycle

```
CREATED ──set-seats──▶ SEATS_HELD ──submit-payment──▶ PAYMENT_PENDING ──success──▶ CONFIRMED
   │                      │  (seat change: timer restarts)    │
   │                      │                                   └── 3 attempts failed ──▶ FAILED (seats released)
   └──── timer ran out ───┴──▶ EXPIRED (seats released)
   (debug reset at any time while seats are held ──▶ CANCELLED)
```

- Timer starts when the order is created and restarts on every successful seat change (D5).
- Timer **stops** once payment starts (D6). Payment always ends the order: `CONFIRMED` or `FAILED`.
- Terminal states: `CONFIRMED`, `EXPIRED`, `FAILED`, `CANCELLED` (`OrderStatus.IsTerminal` in
  `shared/types.go`).

---

## 3. Spec interpretations (where the PDF is open or ambiguous)

A reviewer should judge these as deliberate decisions, not omissions. All are also in the README.

| # | Topic | Decision | Reason |
|---|---|---|---|
| I1 | "Retry up to 3 times" | **3 attempts in total**, automatic, same code, 1 s apart. A loop in the workflow; each `ProcessPayment` call has `MaximumAttempts: 1` (D7). | The loop updates state after every attempt, so the UI shows "Attempt 2 of 3" live (R7). |
| I2 | A slow payment | An attempt with no answer in 10 s is a **failed attempt** (D8). | "checks code within 10 seconds". |
| I3 | "After 3 failures, order fails with indicative message" | **Literal reading:** after the 3rd failed attempt the order ends as `FAILED`, its seats are released, and the server sets `failureReason`, e.g. "Payment failed after 3 attempts (attempt 3: payment declined). Your seats have been released. Please start a new booking." (D10). Further payment or seat changes → 409 `INVALID_STATE`. | Follows the spec wording. (An earlier version let the user pay again with seats still held; it was replaced after review.) |
| I4 | Invalid code format | Not exactly 5 digits → HTTP 400 at once; doesn't use an attempt (D9). | Input error, not a payment failure. |
| I5 | When the 15-min timer starts | At order creation, and again on each successful seat change (D5). | Also cleans up orders that never pick seats. |
| I6 | Timer during payment | Stopped; seats can't be changed while paying (D6). Payment always ends the order, so the timer never restarts. | Avoids charging for seats that expire mid-payment. |
| I7 | "Seat Reservation Workflow starts (15min timer)" | Seat reservation is implemented by OrderWorkflow (timer + selection) together with FlightWorkflow (inventory), not a third workflow. | Spec only *requires* one workflow for the entire order; inventory approach is left to the developer. |
| I8 | "Real-time" | Polling (order 1 s, seats 2 s). The countdown ticks locally from `holdExpiresAt`, corrected by the server clock (`X-Server-Time` header) (D11). | Simplest correct option; SSE/WebSockets listed as future work. |
| I9 | Flights | 3 hard-coded flights, 60 seats each, no flight admin (D1). | Spec is about seats and orders, not flight management. |
| I10 | Seat requests | All-or-nothing: if any requested seat is taken nothing changes, and the error names the taken seats. | Clear UX, no partial holds. |
| I11 | Charging / confirmation | Payment is simulated (`ProcessPayment`); confirmation = `book-seats` signal + `SendConfirmation` activity (logs an "email") + on-screen booking reference `FB-XXXXXX`. | No real payment provider or email in scope. |

---

## 4. REST API

Base `http://localhost:8080/api`. Errors are always `{"error":{"code","message","details?"}}`.

| Method & path | Temporal call | Success | Notable errors |
|---|---|---|---|
| `GET /health` | — | 200 `{"status":"ok","temporal":"up","holdDurationSeconds":900,"testPaymentCodes":bool}` | 503 `"status":"unavailable","temporal":"down"` when Temporal can't be reached |
| `GET /flights` | none (embedded catalog) | 200 | — |
| `GET /flights/{id}/seats` | Query `get-seats` on `flight-{id}` | 200 | 404 `FLIGHT_NOT_FOUND` |
| `POST /orders` `{"flightId"}` | Start `OrderWorkflow` `order-<uuid>` | 201 + `OrderView` | 400, 404 |
| `GET /orders/{id}` | Query `get-order` | 200 | 404 `ORDER_NOT_FOUND` |
| `PUT /orders/{id}/seats` `{"seats":[...]}` (`[]` releases all seats; order back to `CREATED`) | Update `set-seats` | 200 | 409 `SEAT_UNAVAILABLE` (+ `details.seats`), 400 `INVALID_SEAT`, 409 `INVALID_STATE`, 409 `BUSY` |
| `POST /orders/{id}/payment` `{"code"}` | Update `submit-payment` | **202** | 400 `INVALID_PAYMENT_CODE`, 409 `INVALID_STATE` |
| `POST /debug/reset` | Signal `reset-seats` to every flight | 200 | 500 if Temporal is unreachable. **Debug tool**, see Section 6. |

Every response carries `X-Server-Time`. `OrderView` fields: `orderId, flightId, status, seats,
holdExpiresAt (null while paying or finished), payment{attempts,maxAttempts,lastError},
failureReason, confirmationCode, createdAt, updatedAt`. `seats` keeps the last selection even after
the seats are released (`EXPIRED`, `FAILED`, `CANCELLED`); the web app labels them "Seats (released)".

---

## 5. Requirement traceability

For each requirement: where it is implemented, which automated tests prove it, and how to see it.
Test names are exact Go/Vitest test names. Paths are relative to the repo root.

| ID | Implemented in | Automated evidence | Manual check |
|---|---|---|---|
| **R1** Seat inventory, no double booking | `FlightWorkflow`: `hold-seats` Update handler (non-blocking, so atomic) and `flightState.hold` / `release` / `book` in `flight_workflow.go`. After an unclear `HoldSeats` failure the order re-checks the flight (`flightHolds` → `HeldSeats` activity → Query `get-order-seats`), so a lost answer doesn't leave them out of step (if that query also fails, see Known limitations) | `TestFlight_HoldSeats`, `TestFlight_OrderSeatsQuery`, `TestOrder_HoldSeatsAnswerLost_FlightHasTheSeats_ChangeAccepted`, `TestOrder_HoldSeatsAnswerLost_FlightDoesNotHaveThem_OrderUnchanged`, `TestHeldSeats`, `TestFlight_ConflictIsAllOrNothing`, `TestFlight_ReholdReplacesPreviousSelection`, `TestFlight_ReleaseAndBook`; integration `TestRaceForTheSameSeat` (5 orders race for one seat → exactly 1 × 200, 4 × 409), `TestConflictIsAllOrNothing` | Two browsers, same seat: the second gets "just got taken by someone else" |
| **R2** 15-min hold, auto-release | `OrderWorkflow.waitForPaymentOrExpiry` (durable timer via `workflow.AwaitWithTimeout`) → `EXPIRED` + `releaseSeats` signal (tried up to 3 times, `signalFlight`). Default `DefaultHoldDuration = 15m` (`shared/names.go`) | `TestOrder_StartsCreatedWithTimerRunning_ExpiresWithoutSeats`, `TestOrder_SeatChangeResetsTimer_ThenExpiresAndReleases`, `TestOrder_CustomHoldDuration`, `TestOrder_ReleaseSignalIsRetried`; integration `TestHoldExpires`; durability script scenario 1 (timer fires correctly even though the worker was down) | Run worker and server with `-config config.test.json` (20 s hold), hold a seat, wait |
| **R3** Timer refresh on seat change | `handleSetSeats` → `restartTimer` | `TestOrder_SeatChangeResetsTimer_ThenExpiresAndReleases` (change at min 10 → expires at min 25); integration `TestSeatChangeFreesOldSeatsAndResetsTimer` | Change seats and watch the countdown jump back |
| **R4** 10 s payment timeout | `pay`: `ScheduleToCloseTimeout` and `StartToCloseTimeout` both `shared.PaymentAttemptTimeout` (10 s), so queue time counts too | `TestOrder_PaymentActivityOptions` (asserts both 10 s timeouts and the activity input), `TestOrder_PaymentErrorIsNotRetriedByTemporal` (a retryable "gateway glitch" on attempt 1 is not retried by Temporal: the activity runs once per attempt, Temporal attempt 1 each time, and the loop moves on to attempt 2), `TestOrder_PaymentTimeoutsThreeTimes_OrderFails`; integration `TestPaymentTimesOut` (code `99999`: 3 × 10 s ≈ 32 s) | Pay with `99999` |
| **R5** 3 attempts, then the order fails | `pay`: loop `attempt := 1..shared.MaxPaymentAttempts` (3), 1 s pause between; then `failPayment`: status `FAILED`, `failureReason` built on the server, `releaseSeats` | `TestOrder_PaymentFailsTwiceThenSucceeds`, `TestOrder_PaymentFailsThreeTimes_OrderFailsAndSeatsAreReleased`, `TestOrder_PaymentTimeoutsThreeTimes_OrderFails`; integration `TestPaymentDeclinedThreeTimes_OrderFails` (also: paying again → 409) | Pay with `00000`: "Attempt 1 of 3 … 2 … 3", then the "Payment failed" banner |
| **R6** 15% failure simulation | `activities/payment.go` `ProcessPayment`: `rand < FailureRate` (default 0.15, setting `PAYMENT_FAILURE_RATE` in the config file), random delay 0.5–3 s | `TestProcessPayment_FailureRate`, `TestProcessPayment_RealRandomnessIsRoughly15Percent`, `TestProcessPayment_DelayStaysInRange`, `TestProcessPayment_MagicCodes`, `TestProcessPayment_MagicCodesOffByDefault` (with test codes off every code, `11111` included, goes through the 15% path) | Pay with any other 5 digits several times |
| **R7** Real-time status | Query `get-order`; frontend `hooks/usePolling.ts` (1 s order / 2 s seats), `components/CountdownTimer.tsx` + `hooks/useCountdown.ts` (server-clock corrected), `PaymentForm` attempt progress | Frontend `countdown.test.ts`, `PaymentForm.test.tsx`, `client.test.ts` (server time offset); API `TestHealthAndServerTimeHeader`, `TestServerTimeIsTakenWhenResponding` | Watch the countdown and the status badge change |
| **R8** Graceful failures with feedback | Typed errors in `shared` → HTTP mapping in `api/errors.go` (`fromTemporal`); clear `failureReason` / `lastError` texts, all built on the server; UI `StatusBanner` (`CONFIRMED`, `EXPIRED`, `FAILED`, `CANCELLED`), seat-taken message in `OrderPage` | `TestErrorMapping`, `TestUpdate_FinishedOrderIs409`, `TestUpdate_UnknownOrderIs404`, `TestOrder_SeatUnavailable_IsPassedThroughAndStateUnchanged`, `TestOrder_ValidatorsRejectBadRequests`; integration `TestInvalidInput`; frontend `StatusBanner.test.tsx`, `OrderSummary.test.tsx` (released seats labelled), `OrderPage.test.tsx` (seat taken, paying, `FAILED` stops polling) | Try a taken seat, a bad code, `00000`, letting the timer expire, and stopping the worker (API answers a friendly 500 after ~10 s) |
| **R9** One workflow implements the entire order | `OrderWorkflow` covers creation → seats → timer → payment → confirm / fail / expire | All `TestOrder_*` tests; integration `TestHappyPath` | Temporal UI: one `order-…` workflow per order with the full history |
| **R10** Inventory internal | `FlightWorkflow` entity workflow (an option the spec lists explicitly); no external service | `TestFlight_*` | Temporal UI: `flight-FB101/202/303` running |
| **R11** Go + `start-dev` | `backend/` Go 1.27 module `flightbooking`, Temporal Go SDK v1.53; README run instructions | `go test ./...` | — |
| Flow 1 Create order | `POST /orders` → `createOrder` | `TestCreateOrder`, `TestCreateOrder_BadRequests` | "Select seats" on a flight |
| Flow 5 Confirmation message | `confirm`: `book-seats` signal, `SendConfirmation` activity, `confirmationCode` | `TestOrder_PaymentSucceedsFirstTry` (code `FB-3F9A1C`), `TestSendConfirmation`; integration `TestHappyPath` | Pay with `11111` → "You're booked!" + reference |
| Durability (core Temporal value) | State and timers in the Temporal server; deterministic workflow code (`workflow.Now`, no `time.Now`) | `scripts/durability-test.ps1`: kills the worker during a hold, during payment, and right after paying; all orders finish correctly | Kill the worker mid-order, restart it |

---

## 6. Extras beyond the spec (not required; check they don't break anything)

- **Release all seats**: unselecting every seat and pressing "Release all seats" sends an empty
  list; the flight frees all the order's held seats, the order goes back to `CREATED` with no
  seats (paying blocked until seats are picked again) and the timer restarts like any seat change
  (`TestOrder_ClearingAllSeats_ReleasesThemAndBlocksPayment`,
  `TestFlight_EmptyHoldReleasesAllTheOrdersSeats`, `TestSetSeats_EmptyListIsPassedOn`, integration
  `TestClearingAllSeats`, frontend `OrderPage.test.tsx`).
- **Resume booking**: the browser remembers its open order (`localStorage`), and the flights page
  shows "Continue booking" instead of starting a duplicate order (`frontend/src/activeOrder.ts`,
  `FlightsPage.test.tsx`).
- **Debug reset**: "Reset all bookings" at the bottom of the flights page, behind a warning popup
  (`components/DebugReset.tsx`, `DebugReset.test.tsx`). Frees every seat (booked ones included)
  and ends open orders as `CANCELLED` (`TestFlight_DebugResetFreesAllSeatsAndTellsHolders`,
  `TestOrder_ClearedByDebugReset_WhileHoldingSeats`, `TestOrder_ClearedByDebugReset_DuringPayment`,
  `TestDebugReset`). It is unauthenticated: a known limitation for a demo.
- **Test hooks**: payment codes `11111` (always succeeds), `00000` (always declined), `99999`
  (never answers → timeouts), **only when `PAYMENT_TEST_CODES` is `"true"`** (off by default, but `config.json` turns them on for debugging; the UI
  only mentions them when `GET /api/health` says they're on).
- **Config files** (the only source of settings; no environment variables): `HOLD_DURATION`,
  `PAYMENT_FAILURE_RATE`, `PAYMENT_MIN_DELAY`, `PAYMENT_MAX_DELAY`, `PAYMENT_TEST_CODES`,
  `TEMPORAL_ADDRESS`, `API_PORT`. `backend/config.json` holds the assignment's values (15 min hold,
  15% failures, test codes on for debugging) and is used by default; `backend/config.test.json` (20 s
  hold, test codes on) is for the integration, smoke and durability tests; `-config <file>` on the worker and
  the server chooses the file. Missing default file → built-in defaults; missing `-config` file,
  unknown setting or bad value → the program refuses to start (`shared/config.go`; tests
  `TestLoadConfig_*`, `TestReadConfigFile*`, `TestRepositoryConfigFile`,
  `TestRepositoryTestConfigFile`). The 10 s attempt limit and the 3 attempts are constants, not
  settings.
- **Persistence across Temporal restarts**: `--db-filename temporal.db`.

### Known limitations (documented in the README)

Polling rather than push; no auth (anyone with an order link can act on it); starting an order on a
*different* flight leaves the earlier order holding seats until it expires; `FlightWorkflow` never
uses ContinueAsNew (history grows); the dev server is a single SQLite file, not production Temporal;
the debug reset is open; release/book signals are tried 3 times, with no per-seat expiry as a final
safety net; a debug reset that lands between a successful payment and the booking can leave a
`CONFIRMED` order without booked seats (debug-only); if a `HoldSeats` answer is lost **and** the
re-check query also fails (rare), the order keeps its old seats while the flight may hold the new
ones, and if the user then pays, `book-seats` books the flight's (new) set while the order and its
confirmation list the old set; the `OrderWorkflow` change to `FAILED` after 3 failed payments was made without workflow
versioning (`workflow.GetVersion`), so an order started on the old code and replayed by the new
worker could hit a non-determinism error (fine for a demo started fresh; production would use
`GetVersion` or worker versioning).

---

## 7. How to verify (commands)

Prerequisites: Go 1.27+ (per `backend/go.mod`), Node.js LTS, Temporal CLI (README "Prerequisites"). Run from the repo
root, in 4 terminals:

```powershell
temporal server start-dev --db-filename temporal.db
cd backend; go run ./cmd/worker -config config.test.json   # test settings: 20 s hold, test codes on
cd backend; go run ./cmd/server -config config.test.json
cd frontend; npm install; npm run dev                         # http://localhost:5173
```

| Check | Command | Expected |
|---|---|---|
| Backend unit tests | `cd backend; go test -count=1 ./...` | all `ok` (86 tests) |
| Static checks | `cd backend; gofmt -l . ; go vet ./...` | no output |
| Integration (needs the stack with `-config config.test.json`) | `cd backend; go test -tags integration -count=1 ./integration` | 10/10 pass, ~45 s |
| API smoke test (needs worker and server with `-config config.test.json`) | `pwsh scripts/smoke-test.ps1` | 24 PASS, 0 failures |
| Durability (needs the server with `-config config.test.json` and **no** other worker running; the script starts its own with the same file) | `pwsh scripts/durability-test.ps1` | 7 PASS (incl. "reading the order fails (5xx) while no worker runs") |
| Frontend | `cd frontend; npm test; npm run lint; npm run build` | 46 tests pass; lint and build clean |
| Temporal UI | http://localhost:8233 | `flight-*` running; one `order-*` per order with its event history |

**Caution:** the debug reset and the integration tests share the same Temporal data. Don't press
"Reset all bookings" while the integration tests are running.

---

## 8. Reviewer checklist

Mark each row **Met / Partly / Not met** with a one-line reason and evidence (file, test or what you
observed).

| # | Criterion | Verdict | Evidence / notes |
|---|---|---|---|
| A1 | Architecture: Web App → REST (Go) → Temporal (`start-dev`) → Workers (Go) | | |
| A2 | At least one workflow implements the entire order (R9) | | |
| A3 | Seat inventory internal, no double booking (R1, R10) | | |
| F1 | Create a flight order | | |
| F2 | Select N seats → 15-minute hold (R2) | | |
| F3 | Countdown visible; seats changeable; timer refreshes on change (R3, R7) | | |
| F4 | Pay with a 5-digit code; format validated | | |
| F5 | Validation within 10 s per attempt (R4) | | |
| F6 | Success → charge → order management → confirmation message | | |
| F7 | 15% failure simulation (R6) | | |
| F8 | Up to 3 attempts; after 3 failures the order fails with an indicative message (R5, I3) | | |
| F9 | Seats auto-released when the hold expires (R2) | | |
| F10 | Real-time status and timer always visible (R7) | | |
| F11 | Graceful failure handling with user feedback (R8) | | |
| Q1 | Tests exist and pass for the above | | |
| Q2 | Code is simple and explainable; README explains design, decisions and how to run | | |
| Q3 | Nothing in the extras (Section 6) breaks a requirement | | |

Also list anything the spec asks for that you could not find, and anything that looks wrong or
untested.
