# Flight Booking System (Go + Temporal + React)

Home assignment for **Way Security**. A user picks a flight, chooses seats, and pays with a 5-digit
code. Seats are held for 15 minutes (the timer restarts on every seat change) and released
automatically if the user doesn't pay. Payment is checked within 10 seconds, fails 15% of the time
at random, and is tried 3 times. If all 3 fail, the order fails with a clear message and the seats
are released. The page shows a live countdown and the order status.

Everything that happens to an order is driven by **one Temporal workflow per order**. Seat
inventory is a **second kind of workflow, one per flight**, so two people can never get the same seat.

## Architecture

```mermaid
flowchart LR
    subgraph W["Worker (Go)"]
        OW["OrderWorkflow<br/>one per order"]
        FW["FlightWorkflow<br/>one per flight<br/>(seat inventory)"]
        ACT["Activities<br/>HoldSeats · ProcessPayment<br/>· SendConfirmation"]
    end
    UI["Web app<br/>React + Vite<br/>:5173"] -- "REST (polling)" --> API["REST server<br/>Go net/http<br/>:8080"]
    API -- "start / query / update" --> T[("Temporal server<br/>dev server :7233<br/>UI :8233")]
    T <-- "tasks" --> W
    OW -- "HoldSeats activity → Update" --> FW
    OW -- "release / book (Signal)" --> FW
```

- **OrderWorkflow** (`order-<uuid>`) owns one order from start to end: seats, the hold timer,
  payment attempts and the result. Status: `CREATED → SEATS_HELD → PAYMENT_PENDING → CONFIRMED`,
  or it ends as `EXPIRED` (timer ran out) or `FAILED` (3 failed payment attempts); both release the
  seats. (`CANCELLED` only comes from the debug reset below.)
- **FlightWorkflow** (`flight-FB101`, …) owns that flight's 60 seats. Temporal runs one handler
  at a time per workflow, so seat changes on a flight never overlap: no locks, no database.
- The **REST server** has no state of its own. It starts workflows, reads them with Queries and
  changes them with Updates.
- The **web app** polls the order every second and the seat map every 2 seconds. The countdown
  runs locally from the order's `holdExpiresAt`, corrected by the server's clock.

```
backend/
  cmd/worker, cmd/server     the two Go programs
  internal/workflows         OrderWorkflow, FlightWorkflow (+ tests)
  internal/activities        HoldSeats, ProcessPayment, SendConfirmation (+ tests)
  internal/api               REST handlers, error mapping (+ tests)
  internal/shared            names, types, config shared by everything
  internal/flights           the 3 flights (flights.json, embedded)
  integration                end-to-end API tests against the running stack
frontend/src                 pages, components, hooks, API client (+ tests in src/test)
scripts                      smoke-test.ps1, durability-test.ps1
```

## Prerequisites

```powershell
winget install GoLang.Go
```
```powershell
winget install Temporal.TemporalCLI
```
```powershell
winget install OpenJS.NodeJS.LTS
```

Then open a new terminal so the new commands are on the PATH, and install the frontend packages once:

```powershell
cd frontend; npm install
```

## How to run

Four terminals, from the repository root:

| # | Terminal | Command |
|---|---|---|
| 1 | Temporal server | `temporal server start-dev --db-filename temporal.db` |
| 2 | Worker | `cd backend; go run ./cmd/worker` |
| 3 | REST server | `cd backend; go run ./cmd/server` |
| 4 | Web app | `cd frontend; npm run dev` |

| What | URL |
|---|---|
| Web app | http://localhost:5173 |
| REST API | http://localhost:8080/api |
| Temporal UI (see every workflow and its history) | http://localhost:8233 |

`--db-filename temporal.db` makes the dev server save its data to `temporal.db` (git-ignored), so
orders and booked seats survive a restart of Temporal itself. Without it the dev server keeps
everything in memory, and restarting it resets all orders and seats. To start fresh, stop Temporal
and delete `temporal.db`. After restarting Temporal, restart the REST server too: it creates the
flight workflows when it starts.

This runs with the assignment's settings from `backend/config.json`: a 15-minute hold and the
normal 15% payment simulation. The test payment codes (below) are on for debugging; any other
code goes through the 15% simulation. To run with other settings, start
both programs with `-config <file>` (see below).

### Settings: config files

The worker and the REST server read their settings from a JSON config file when they start. It is
the only source of settings. To change one, edit the file and restart both programs.

| File | Used for | Values |
|---|---|---|
| [`backend/config.json`](backend/config.json) | Normal runs (used when `-config` isn't given) | The assignment's: 15-minute hold, 15% failures. Test codes on for debugging (set `false` for a real deployment) |
| [`backend/config.test.json`](backend/config.test.json) | The integration, smoke and durability tests | Same, but a 20-second hold |
| `backend/config.local.json` (git-ignored, create it yourself) | Your own demo settings, e.g. a 2-minute hold | Anything |

`-config <file>` chooses the file, e.g. `go run ./cmd/server -config config.test.json` (pass the
same file to the worker and the server). Without `-config`, `config.json` is used, and if it doesn't
exist the built-in defaults below apply. A file given with `-config` must exist, or the program
refuses to start. A setting a file leaves out keeps its default. Unknown setting names and bad
values stop the program with an error. Keys starting with `_` are comments. The start-up log shows
which file was used (`configFile=...`).

The spec rules (10 seconds per payment attempt, 3 attempts) are fixed in the code on purpose
(`shared/names.go`); they aren't settings. They are requirements that never differ between runs,
so changing them should take a reviewed code change, not a config edit.

| Setting | Default | Used by | Meaning |
|---|---|---|---|
| `HOLD_DURATION` | `15m` | server | Seat hold time, e.g. `30s` or `2m` for demos |
| `PAYMENT_FAILURE_RATE` | `0.15` | worker | Chance a payment attempt is declined |
| `PAYMENT_MIN_DELAY` / `PAYMENT_MAX_DELAY` | `500ms` / `3s` | worker | Simulated payment processing time |
| `TEMPORAL_ADDRESS` | `localhost:7233` | both | Temporal server |
| `API_PORT` | `8080` | server | REST port |
| `PAYMENT_TEST_CODES` | `false` | worker + server | Turns on the test payment codes below (the server only uses it to tell the web app). `config.json` sets it to `true` for debugging |

For a demo, create `backend/config.local.json`, for example
`{"HOLD_DURATION": "2m", "PAYMENT_TEST_CODES": "true"}`, and start both programs with
`-config config.local.json`.

### Test payment codes (only with `"PAYMENT_TEST_CODES": "true"`)

| Code | Behaviour |
|---|---|
| `11111` | Always succeeds |
| `00000` | Always declined → 3 attempts → order `FAILED` with a message, seats released |
| `99999` | Never answers → each attempt times out at 10 s → order `FAILED` after ~32 s |
| any other 5 digits | Real simulation: 15% declined, random delay |

### Debug tool: reset all bookings

At the bottom of the flights page, **Reset all bookings** (after a warning popup) makes every
seat on every flight available again, paid bookings included, and cancels any booking in
progress. It's for testing and demos only. It calls `POST /api/debug/reset`, which sends the
`reset-seats` signal to each flight workflow. The flight frees its seats and sends `order-cleared`
to every order that was holding seats, and those orders end as `CANCELLED` with a clear message.

## How to test

| What | Command | Needs the stack running? |
|---|---|---|
| Go unit tests (86) | `cd backend; go test ./...` | No |
| Frontend tests (46) | `cd frontend; npm test` | No |
| Frontend build + lint | `npm run build; npm run lint` | No |
| API end-to-end tests (10) | `cd backend; go test -tags integration -count=1 -v ./integration/...` | Yes, worker + server with `-config config.test.json` |
| API smoke script (24 checks) | `pwsh scripts/smoke-test.ps1` | Yes, worker + server with `-config config.test.json` |
| Durability (kill the worker mid-order) | `pwsh scripts/durability-test.ps1` | Yes, server with `-config config.test.json`, but **stop your own worker first**: the script runs its own (with the same file) |

The workflow unit tests use Temporal's test environment, which skips time: a 15-minute hold is
tested in milliseconds. Results of the last full run, including the manual browser checklist,
are in [QA.md](QA.md).

## Design decisions

| # | Decision | Why |
|---|---|---|
| D1 | 3 hard-coded flights in `flights.json`, embedded in the binary | The task is about seats, not flight search. 3 flights show inventory is per flight |
| D2 | One `FlightWorkflow` per flight owns its seats ("entity workflow") | Temporal handles one change at a time per workflow → no double booking without locks or a database. The spec leaves the inventory approach open |
| D3 | One `OrderWorkflow` per order owns the whole order | Required by the spec |
| D4 | Holding seats: Order → activity → **Update** on the flight. Releasing/booking: Order → **Signal** to the flight | Holding needs an answer ("ok" / "seat taken"). Release and book need no answer, so a one-way signal is enough; because a signal can still fail to be delivered, the order tries each one up to 3 times (`signalFlight`). A workflow can't call another workflow's Update directly, so an activity does it |
| D5 | The 15-minute timer starts when the order is created and restarts on every successful seat change | Also cleans up orders where no seats were ever picked |
| D6 | The timer stops once payment starts (and never restarts: payment ends the order either way); seats can't change during payment | Payment takes at most ~32 s; expiring in the middle of a payment would be confusing |
| D7 | "3 retries" = 3 attempts with the same code, written as a loop in the workflow (each activity call has `MaximumAttempts: 1`) | So the UI can show "attempt 2 of 3" live. A Temporal RetryPolicy with 3 attempts would also work but hides the progress |
| D8 | A timed-out attempt counts as a failed attempt | The spec says the code is checked within 10 seconds |
| D9 | A code that isn't exactly 5 digits is rejected at once and doesn't use an attempt | It's an input error, not a payment failure |
| D10 | After 3 failed payment attempts the order ends as `FAILED`: the seats are released and the server sets an indicative `failureReason` (which attempt failed and why) that the page shows | The spec says "After 3 failures, order fails with indicative message". Releasing at once frees the seats for others |
| D11 | "Real-time" = the browser polls (order 1 s, seats 2 s) | Simplest thing that works; push is future work |
| D12 | No database, no login, no real payment provider | Out of scope; Temporal holds all state |
| D13 | Vite + React + TypeScript, hand-built seat map, plain CSS | Seat status comes from our backend; a seat-map library would fight that. Fewer dependencies to explain |
| D14 | Go standard library `net/http` for REST | Go 1.22 routing is enough; nothing extra to learn or explain |
| D15 | Test hooks: a test config file (`config.test.json`, chosen with `-config`) and magic payment codes, the codes only when `PAYMENT_TEST_CODES` is `"true"` | Expiry, failure and timeout can be shown in seconds instead of minutes, while any other code always uses the real 15% simulation. `config.json` turns the codes on for debugging; a real deployment would turn them off, since `11111` skips payment |

Full reasoning: [PROJECT_PLAN.md](PROJECT_PLAN.md), section 2.

## Spec interpretations

The spec leaves some points open. What I chose:

- **When does the 15-minute timer start?** When the order is created, and again on every seat change.
- **"Refreshable on seat change"**: a successful seat change restarts the full 15 minutes. A failed
  change (seat taken) does not touch the timer or the seats already held.
- **What happens to the timer during payment?** It stops (payment ends the order either way). Seats
  can't be changed while paying.
- **"Retries"**: 3 attempts in total with the same code, 1 second apart.
- **Does a timeout count as a failure?** Yes, each attempt has a 10-second limit.
- **What happens after the last failure?** As the spec says: the order fails (`FAILED`) with an
  indicative message, built on the server, e.g. "Payment failed after 3 attempts (attempt 3:
  payment declined). Your seats have been released. Please start a new booking." The seats go
  back to the flight.
- **Invalid code format**: rejected right away (HTTP 400) and doesn't use an attempt.
- **Seat requests are all-or-nothing**: if any requested seat is taken, nothing changes, and the
  error says which seats were taken.
- **Removing all seats**: allowed. Unselect everything and press "Release all seats": the seats go
  back on sale, the order returns to `CREATED` (no seats, so it can't be paid yet) and the timer
  restarts like any seat change.

## Temporal concepts used

| Concept | Where | What it does here |
|---|---|---|
| Workflow | `workflows/order_workflow.go`, `flight_workflow.go` | Durable code: state, timers and progress survive worker crashes and restarts |
| Activity | `activities/` | The parts that talk to the outside world or may fail: holding seats, payment, confirmation |
| Entity workflow | `FlightWorkflow` | A long-running workflow that *is* a flight's seat inventory |
| Update (+ validator) | `set-seats`, `submit-payment` on the order; `hold-seats` on the flight | A change that returns an answer. The validator rejects bad requests before anything is recorded in history |
| Query | `get-order`, `get-seats`, `get-order-seats` | Read-only view of a workflow's state, used by the REST API (and by the `HeldSeats` activity to double-check a hold) |
| Signal | `release-seats`, `book-seats`, `reset-seats`, `order-cleared` | One-way messages: order → flight (`workflow.SignalExternalWorkflow`), and the debug reset (REST → flight → orders) |
| Durable timer | `workflow.AwaitWithTimeout` in `waitForPaymentOrExpiry` | The hold timer; restarted on seat change, stored in the Temporal server |
| Activity timeout | `ScheduleToCloseTimeout` and `StartToCloseTimeout`, both 10 s, on `ProcessPayment` | The 10-second payment limit, counted from when the attempt is queued (so waiting for a free worker counts too) |
| Retry policy | `MaximumAttempts: 1` for payment (the loop does the retries), `3` for HoldSeats, `NonRetryableErrorTypes` for business errors | Retry real glitches, never retry "seat taken" or "declined" |
| Workflow ID reuse | `USE_EXISTING` conflict policy in `api/startup.go` | The REST server can start the flight workflows on every launch without duplicates |
| Time-skipping tests | `testsuite` in `*_workflow_test.go` | Tests a 15-minute hold in milliseconds |

## Known limitations

- Polling, not push: the UI can be up to 1 second behind (2 s for other people's seats).
- Starting a booking on a **different** flight leaves an earlier unfinished order holding its seats
  until its timer runs out (there's no "cancel order" button). Same flight → the app resumes the
  existing order.
- No user accounts: anyone with an order's link can see and act on that order.
- The debug reset (`POST /api/debug/reset`) is open to anyone who can reach the API. A real
  deployment would remove it or put it behind an admin login.
- `FlightWorkflow` runs forever and doesn't use ContinueAsNew. That's fine for a demo, but a real
  flight with thousands of changes would need it to keep its history small.
- If the worker is down, reading an order waits ~10 s and then returns a friendly error; the UI
  recovers once the worker is back.
- Signals between workflows (release, book) are tried 3 times. If the flight workflow is gone for
  longer than that, seats stay in their old state; a per-seat expiry inside `FlightWorkflow`
  would be the safety net (future work).
- Debug reset only: a reset that lands in the instant between a successful payment and the flight
  booking the seats can leave that order `CONFIRMED` with no booked seats. It's a debug tool, so
  this isn't handled.
- After an unclear `HoldSeats` failure (e.g. a timeout) the order asks the flight what it really
  holds, so a lost answer doesn't leave them out of step. If that question fails too (rare), the
  order keeps its old seats while the flight may hold the new ones until the order ends. If the user
  then pays, `book-seats` books the seats the flight holds (the new set), while the order and its
  confirmation list the old set.
- The `OrderWorkflow` logic changed (3 failed payments now end the order as `FAILED`) without
  Temporal workflow versioning (`workflow.GetVersion`). An order started on the old code and still
  open when the new worker replays it could fail with a non-determinism error. Fine for a demo
  started fresh; a real deployment would use `GetVersion` or worker versioning.
- The Temporal dev server stores its data in one local SQLite file (`temporal.db`). That's fine for
  a demo; production would run Temporal on PostgreSQL, MySQL or Cassandra.
- If Temporal is restarted **without** `--db-filename` (empty database), the flight workflows are
  gone until the REST server is restarted (it creates them at start-up). In between, creating an
  order still works but the seat map returns 404 and holding seats fails with 500. Restarting the
  REST server fixes it (see "Run it"). A real system would recreate a missing flight workflow on
  demand instead.
- Each browser remembers only one booking in progress (for the flights page's "Continue booking"
  banner). Opening another order's link in the same browser replaces it. The other order keeps
  running and can still be opened from its link.

## Future work (for a larger project)

- Push updates (Server-Sent Events / WebSockets) instead of polling
- A real payment provider with idempotency keys; payment as a child workflow
- A database for searching orders and booking history; Temporal search attributes
- Flight search, dates, prices, seat classes, real aircraft layouts
- User accounts and login, booking history, cancellation and refunds, a "Cancel order" button
- A per-seat expiry inside `FlightWorkflow` as a safety net; ContinueAsNew
- Limits: max seats per order, rate limiting, protection against people holding many seats
- Real confirmation emails and notifications
- Docker Compose for one-command start-up, a CI pipeline, deployment
- Metrics and tracing, Temporal Cloud
- Load tests for seat contention

## Demo script (~5 minutes)

<!-- The demo runs with the normal settings (config.json, 15-minute hold). For a shorter hold, e.g. to show expiry
     without waiting 15 minutes, start the worker and server with `-config config.local.json` (see Settings). -->

1. Show the architecture diagram above and the two workflows in the Temporal UI (http://localhost:8233).
2. Book FB101 in two browser windows (one normal, one private) and try the same seat → the second gets "just got taken by someone else".
3. Change seats → the timer restarts. Open the order in the Temporal UI and show the history
   (updates, activities, timer).
4. Pay with `00000` → "Attempt 1 of 3 … 2 … 3", then the order fails with a clear message and the
   seats are released. Start again and pay with `11111` (or a normal code) → confirmation with a
   booking reference.
5. Hold seats, kill the worker (Ctrl+C in its terminal), wait, start it again → the order carries on
   (or expires on time if you waited past the hold). This is why Temporal: the state lives in
   the Temporal server, not in the worker.
6. Point at the design decisions and future work in this README.
