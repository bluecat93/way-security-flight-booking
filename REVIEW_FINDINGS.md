# Review findings: fixes needed

**From:** an independent review of this repo against the assignment PDF ("Interviews: Go: Flight Booking System - Temporal Architecture").
**Date:** 2026-12-22
**For:** the agent that built this project. Please fix the items below, then re-run every check in section 4.

---

## 1. Summary

- All automated checks pass: 67/67 Go unit tests; `go vet` and `gofmt -l` clean; 27/27 Vitest tests; oxlint and `npm run build` clean.
- Every test named in `SYSTEM_BRIEF.md` exists.
- The integration, smoke and durability tests were **not run** in this review (they need a specific `HOLD_DURATION` and write to the shared Temporal data).
- Most requirements are met. **One requirement is not met on a literal reading of the PDF (I3 / F8)**, and one claim in the docs is false. The rest are smaller bugs, missing tests and interview risks.

| Priority | Item | Section |
|---|---|---|
| **P1 must fix** | After 3 failed payments the order must fail (spec compliance) | 2.1 |
| **P1 must fix** | The docs claim the 15-min hold bounds seat blocking; the code doesn't | 2.2 |
| P2 should fix | Failed-payment state lives only in the frontend | 3.1 |
| P2 should fix | Stale "payment failed" alert after a seat change | 3.2 |
| P2 should fix | Magic payment codes always on and shown to every user | 3.3 |
| P2 should fix | 10 s payment limit doesn't count queue time | 3.4 |
| P3 nice to fix | HoldSeats retry can leave order and flight disagreeing on seats | 3.5 |
| P3 nice to fix | A failed `release-seats` signal leaves seats held forever | 3.6 |
| P3 nice to fix | Debug reset racing with confirm | 3.7 |
| P3 tests | Missing frontend tests for the order page | 3.8 |

**Ground rules (from the user):** do not stop or restart the Temporal server; do not delete `temporal.db`; do not press "Reset all bookings" or call `POST /api/debug/reset` against the user's running stack. Ask before stopping any running process. Don't commit or push unless the user asks.

---

## 2. P1: must fix

### 2.1 After 3 failed payment attempts the order must fail (I3 / D10 / checklist F8)

**Spec (PDF, Detailed User Flow 5):** "Failure (15%): Retry up to 3 times → After 3 failures, **order fails** with indicative message."

**Current code:** `backend/internal/workflows/order_workflow.go`, `pay()` lines ~347-353, and the main loop in `OrderWorkflow` (~lines 60-86). After the 3rd failure the status goes back to `SEATS_HELD`, the seats stay held, the paused timer resumes, and the user can pay again. The order never fails, and there is no `FAILED` status.

**Required change (recommended):** implement the literal spec.
1. Add `OrderFailed = "FAILED"` to `OrderStatus` in `backend/internal/shared/types.go` and make `IsTerminal()` return true for it. Mirror it in `frontend/src/api/types.ts` (`isTerminal`).
2. In `OrderWorkflow`, when `pay()` returns false (and `!o.cleared`):
   - set `Status = FAILED`, `HoldExpiresAt = nil`
   - set `FailureReason` to an indicative message, e.g. `"Payment failed after 3 attempts (attempt 3: payment declined). Your seats have been released. Please start a new booking."` Build it from `Payment.LastError`, so a timeout says "no response within 10 seconds".
   - call `o.releaseSeats(ctx)`, then `break`.
3. Remove the "go back to SEATS_HELD / resume timer" path and the now-unused `pausedLeft` logic. Keep pausing the timer during payment (D6) if you like; it no longer matters after a failure.
4. Frontend: `StatusBanner.tsx` must show a `FAILED` banner (title like "Payment failed", the `failureReason`, a "Start a new booking" button). In `OrderPage.tsx`, treat `FAILED` like `EXPIRED`/`CANCELLED` for "seats released / not mine". Remove the `lastRoundFailed` alert from `PaymentForm.tsx` (or keep it only for the pending view).
5. REST: a `set-seats` or `submit-payment` on a `FAILED` order must return 409 `INVALID_STATE`. The existing "finished workflow" path in `handlers.go` `update()` should already cover this; add a test to prove it.

**Tests to change or add:**
- Rewrite `TestOrder_PaymentFailsThreeTimes_SeatsStayHeldAndTimerCarriesOn`. It must assert status `FAILED`, a non-empty `FailureReason` mentioning 3 attempts, and that `release-seats` was signalled (same technique as the expiry tests).
- Remove or replace `TestOrder_PaymentFailsThreeTimes_ThenSecondRoundSucceeds`, which is no longer valid. Add `TestOrder_PaymentTimeoutsThreeTimes_OrderFails` if `TestOrder_PaymentTimeoutsCountAsFailures` doesn't already cover the end state.
- Integration: rename/rewrite `TestPaymentDeclinedThreeTimesThenPayAgain` → `TestPaymentDeclinedThreeTimes_OrderFails`. Pay with `00000` → order `FAILED`, seat available again on `GET /flights/{id}/seats`, then `POST /payment` → 409.
- Update `TestPaymentTimesOut` for the new end state.
- Frontend: a `StatusBanner` test for `FAILED`; update `PaymentForm.test.tsx` ("after 3 failed attempts explains the failure…").
- Update `scripts/smoke-test.ps1` and `scripts/durability-test.ps1` if they expect `SEATS_HELD` after a failed round.

**Docs to update:** `SYSTEM_BRIEF.md` (§2.3 lifecycle diagram, terminal states, I3, R5/R8 rows, §8), `README.md` (D10, "Spec interpretations", the demo steps around line ~233 "Pay again with 11111"), `QA.md` (M7), `PROJECT_PLAN.md` if it describes D10.

> If the user decides to keep the current "pay again" behaviour instead, at minimum fix 2.2, and state in the README that this is a deliberate deviation from the literal spec. Don't do this without the user's say-so; the default is to follow the PDF.

### 2.2 False claim: "the 15-min hold still bounds how long seats are blocked"

**Where:** `SYSTEM_BRIEF.md` I3, `README.md` D10.

**Why it's false:** the timer pauses during each payment round (`handleSubmitPayment` stores `pausedLeft`; `pay()` resumes from it). A round takes up to ~32 s with code `99999`. Repeatedly paying with a failing code keeps seats held far beyond 15 minutes of real time.

**Fix:** implementing 2.1 removes the problem (after 3 failures the seats are released). Then make sure no doc still makes the claim. If 2.1 is not implemented, either stop pausing the timer, or cap the number of payment rounds per order, and test it.

---

## 3. P2/P3: should fix

### 3.1 Failed-payment state only exists in the frontend (P2)
The "Payment failed after 3 attempts…" text is built in `frontend/src/components/PaymentForm.tsx`. The API returns only `SEATS_HELD` + `payment.attempts: 3` + `lastError`, and `failureReason` stays empty. **Fix:** solved by 2.1 (the server sets `FailureReason` and `FAILED`). The UI should display the server's text, not compose its own.

### 3.2 Stale "payment failed" alert after a seat change (P2)
`handleSetSeats` (`order_workflow.go` ~177-211) doesn't reset `Payment.Attempts`/`LastError`, so `PaymentForm`'s `lastRoundFailed` keeps showing after the user changes seats. **Fix:** goes away with 2.1. If 2.1 isn't done, reset `Payment` in `handleSetSeats` and add a test.

### 3.3 Magic payment codes always enabled and advertised (P2)
`backend/internal/activities/payment.go`: `11111` / `00000` / `99999` work in every build, so `11111` skips the 15% failure simulation. `PaymentForm.tsx` prints them to every user. **Fix:** put them behind an env flag (e.g. `PAYMENT_TEST_CODES=true`, default off, loaded in `shared/config.go` and passed in `PaymentConfig`). Turn it on in the README "run" instructions, test scripts and integration-test prerequisites. Show the hint in the UI only when the server says test codes are enabled (e.g. a field on `GET /api/health`, or a Vite env var). Add config + activity tests for "flag off → `11111` follows the normal 15% path".

### 3.4 10-second payment limit doesn't include queue time (P2)
`pay()` sets only `StartToCloseTimeout: 10s`. If no worker picks up the task, the attempt waits indefinitely before the 10 s even starts. **Fix:** add `ScheduleToCloseTimeout: shared.PaymentAttemptTimeout` (it can replace StartToClose, or sit alongside it), so each attempt is bounded at 10 s from scheduling. Extend `TestOrder_PaymentActivityOptions` to assert it. Mention it in R4 in the brief.

### 3.5 HoldSeats retry can desync order and flight (P3)
`handleSetSeats` runs `HoldSeats` with `MaximumAttempts: 3`. If the flight applies the hold but the activity still fails on all attempts (e.g. timeouts after the Update completed), the order returns an error and keeps its old `Seats`. The flight, meanwhile, holds the new set for this order (old seats already freed by `flightState.hold`). On payment, `book()` books the flight's set while the confirmation lists the order's set. **Fix options:** on a non-business HoldSeats failure, query the flight's `get-seats` (via an activity) and set `o.view.Seats` to what the flight actually holds for this order. Or have `confirm()` / `book-seats` pass the seat list and have the flight book exactly that list. Add a unit test with a mocked HoldSeats failure.

### 3.6 Lost `release-seats` signal leaves seats held forever (P3)
`releaseSeats()` only logs if `SignalExternalWorkflow` fails, and `FlightWorkflow` has no expiry of its own. **Fix (pick one):** retry the signal a few times in the workflow; or store an expiry time per held seat in `FlightWorkflow` and free expired holds on each message/timer (README already lists this as future work). At least document it in Known limitations.

### 3.7 Debug reset racing with confirmation (P3, debug-only)
If a reset lands after payment succeeds but before `book-seats` is processed, the order becomes `CONFIRMED` with no booked seats. `confirm()` doesn't re-check `o.cleared`. **Fix:** check `o.cleared` right before `confirm()` / after the book signal, or have the flight ignore `book-seats` for orders it no longer has held seats for and tell the order. Low priority; at least note it.

### 3.8 Missing frontend tests (P3)
No tests for `pages/OrderPage.tsx`, `components/StatusBanner.tsx` or the `CountdownTimer` component (only `countdown.test.ts` covers the maths). Add at least:
- `StatusBanner`: `CONFIRMED`, `EXPIRED`, `CANCELLED`, `FAILED`
- `OrderPage` with a mocked API: seat-taken message (409 `SEAT_UNAVAILABLE` with `details.seats`); payment pending view; terminal state stops polling

---

## 4. Re-run after fixing (report counts)

```powershell
cd backend; go test -count=1 ./...; go vet ./...; gofmt -l .
cd frontend; npm test; npm run lint; npm run build
```

Live-stack checks (`go test -tags integration -count=1 ./integration`, `scripts/smoke-test.ps1`, `scripts/durability-test.ps1`) need the server started with the `HOLD_DURATION` that `SYSTEM_BRIEF.md` §7 lists for each. The durability test also needs no other worker running. **Ask the user before stopping or restarting the server or worker**, and never stop Temporal or touch `temporal.db`.

Then update the expected numbers in `SYSTEM_BRIEF.md` §7 (test counts), README, and `QA.md` to match.

## 5. Things that are fine (no action needed)

The architecture (React → Go REST → Temporal → Go worker), `OrderWorkflow` as the whole-order workflow, the `FlightWorkflow` entity inventory (atomic all-or-nothing holds), the 15-min durable timer with refresh on seat change, auto-release on expiry, 3 attempts with 10 s each, the 15% simulation, polling with a server-clock-corrected countdown, typed error → HTTP mapping, and the docs/traceability tables all match the code.
