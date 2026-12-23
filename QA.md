# QA report

Test run: 2026-12-20, Windows 11, Go 1.27.5, Temporal CLI dev server, Node 26, against the
real stack (Temporal dev server + worker + REST server + Vite dev server).
Plan and checklist: [PROJECT_PLAN.md](PROJECT_PLAN.md), section 7.

> **Update 2026-12-22 (review fixes).** After an independent review the behaviour after 3 failed
> payment attempts now follows the spec literally: the order ends as `FAILED`, its seats are
> released, and the server sets the message. The test payment codes are now off unless the
> setting `PAYMENT_TEST_CODES` turns them on. Rows still marked ⏳ are manual browser checks that
> have not been repeated since the change.
>
> **Update 2026-12-22 (config files).** Settings now come only from a config file, chosen with
> `-config` (no environment variables). The automated checks below were re-run against the real
> stack with worker and server started with `-config config.test.json` (20 s hold, test codes on).

## Summary

| Level | How to run | Result |
|---|---|---|
| Go unit tests (workflows on Temporal's time-skipping test env, activities, HTTP handlers, config, flight catalog) | `cd backend; go test -count=1 ./...` | ✅ 86 pass (2026-12-23) |
| Frontend unit tests (seat map, countdown, payment form, status banner, order summary, order page, debug reset, API client, flights page) | `cd frontend; npm test` | ✅ 46 pass (2026-12-23) |
| Frontend build + lint | `npm run build`, `npm run lint` | ✅ clean (2026-12-22) |
| API end-to-end, Go (`integration` tag) | `go test -tags integration -count=1 -v ./integration/...` | ✅ 10 pass (~45 s, 2026-12-22) |
| API smoke script | `pwsh scripts/smoke-test.ps1` | ✅ 24 checks pass (2026-12-22) |
| Durability: kill/restart the worker | `pwsh scripts/durability-test.ps1` | ✅ 7 checks pass (2026-12-22) |
| Manual browser checklist | below | ✅ 12 pass, M7/M8 to repeat after the change (⏳), 1 not run (M14) |

No open failures.

## Automated end-to-end tests (`backend/integration`)

These talk to the running REST server over HTTP. They pick free seats at run time, so they can be
run again and again against the same dev server (confirmed seats stay booked until the dev server
restarts).

| Test | Checks | Result |
|---|---|---|
| `TestHappyPath` | hold 2 seats → pay `11111` → `CONFIRMED`, `FB-XXXXXX` code, seats `booked`; changing seats afterwards → 409 `INVALID_STATE` | ✅ |
| `TestRaceForTheSameSeat` | 5 orders ask for the same seat at the same moment → exactly 1 × 200, 4 × 409 `SEAT_UNAVAILABLE` | ✅ |
| `TestConflictIsAllOrNothing` | asking for one taken + one free seat → 409 naming only the taken seat; the free one is **not** held | ✅ |
| `TestSeatChangeFreesOldSeatsAndResetsTimer` | new seat held, old seat available and takeable by another order, `holdExpiresAt` moved later | ✅ |
| `TestClearingAllSeats` | an empty seat list → 200, order `CREATED` with no seats, both seats available again, paying → 409 `INVALID_STATE` | ✅ |
| `TestHoldExpires` | 20 s hold → `EXPIRED` with reason, seat available, paying afterwards → 409 | ✅ |
| `TestPaymentDeclinedThreeTimes_OrderFails` | `00000` → 3 attempts declined → `FAILED` with "Payment failed after 3 attempts…", seat available again; paying or changing seats afterwards → 409 `INVALID_STATE` | ✅ |
| `TestPaymentTimesOut` | `99999` → each attempt times out at 10 s → `FAILED` after ~32 s, reason says "no response within 10 seconds", seat available again | ✅ |
| `TestInvalidInput` | pay before holding → 409; unknown seat → 400 `INVALID_SEAT`; codes `123`, `abcde`, `123456`, empty → 400 `INVALID_PAYMENT_CODE` with attempts still 0; unknown flight/order → 404 | ✅ |
| `TestHealth` | `/api/health` → 200, `temporal: "up"`, `holdDurationSeconds: 20`, `testPaymentCodes: true` | ✅ (2026-12-22; new fields not yet re-run live) |

## Durability (`scripts/durability-test.ps1`)

The script starts its own worker, kills it with `Stop-Process -Force` at bad moments, and starts it again.

| # | Scenario | Result |
|---|---|---|
| D1 | Worker killed while a seat is held, kept down **longer than the 20 s hold**, restarted | ✅ While the worker was down, reading the order returned a 5xx (checked by the script). The timer lives in the Temporal server, so on restart the order moved to `EXPIRED` straight away and the seat was released |
| D2 | Worker killed during payment attempt 1 (`99999`), restarted after 5 s | ✅ Temporal timed attempt 1 out at 10 s, attempts 2 and 3 ran on the new worker, then `FAILED` after 3 attempts |
| D3 | Worker killed right after paying with `11111`, restarted after 5 s | ✅ Payment resumed, order `CONFIRMED`, seat `booked` |

Observed while the worker is down: the REST API can still **start** workflows, but anything that needs the
worker (reading an order or a seat map, holding seats) waits and then returns a clean
`500 INTERNAL` "Something went wrong on our side. Please try again in a moment." after ~10 s. The UI shows
that message and recovers by itself when the worker is back (it keeps polling).

## Manual checklist (PROJECT_PLAN.md 7.3)

Server ran with a 2-minute hold. "Second user" steps were done with a second order created through the API.

| # | Scenario | Result | Notes |
|---|---|---|---|
| M1 | List flights, book FB101 | ✅ | Order page opens, "Choose your seats", timer running |
| M2 | Select seats, Hold | ✅ | Seats shown as "held for you", timer reset to the full hold |
| M3 | Other user takes my selected seat before I click Hold | ✅ | "Sorry, 1B just got taken by someone else. Please pick other seats." Seat shown as taken; other user unaffected |
| M4 | Change seats | ✅ | Timer restarts; the released seat was immediately taken by the other order (HTTP 200) |
| M5 | Wait until the timer hits 0 | ✅ | "Your seat hold expired after 2 minutes without payment. The seats have been released." Seat back to available |
| M6 | Pay with a normal code | ✅ | `CONFIRMED`, booking reference shown, seats booked |
| M7 | Pay with `00000` | ⏳ | Expected: "Attempt N of 3" + "Attempt 1: payment declined. Trying again…", then the red "Payment failed" banner: "Payment failed after 3 attempts (attempt 3: payment declined). Your seats have been released. Please start a new booking." Seats shown as free |
| M8 | Pay with `99999` | ⏳ | Expected: ~10 s per attempt, then `FAILED` after ~32 s with "no response within 10 seconds" |
| M9 | Codes `123`, `abcde` | ✅ | Pay button stays disabled, "The code must be exactly 5 digits."; the API also rejects them without using an attempt |
| M10 | Refresh / leave and come back | ✅ | Same state and correct timer. Leaving to the flights page shows "You have a booking in progress → Continue booking" (fixed during QA: it used to start a second order) |
| M11 | Temporal UI / CLI | ✅ | `flight-FB101/202/303` running; each order is one `order-…` workflow whose history shows updates (seat changes, payment), activities (HoldSeats, ProcessPayment, SendConfirmation), timers and the book-seats signal |
| M12 | Kill worker during hold | ✅ | Durability D1 |
| M13 | Kill worker during payment | ✅ | Durability D2, D3 |
| M14 | Stop the Temporal server | ⏭️ not run | Not run, so the shared dev server wasn't disturbed. The closest check (worker down, above) gives a clean 500 + friendly UI message |
| M15 | Double-click Pay / click seats fast | ✅ | One payment request sent (button disables while submitting); server also rejects a second payment with 409 `INVALID_STATE`/`BUSY` |

## Bugs found and fixed during QA

| Bug | Fix |
|---|---|
| Countdown showed `00:31` for a 30 s hold | `X-Server-Time` header is now stamped when the response is sent, not when the request arrives |
| Payment progress said "Previous attempt 1: … Retrying…" even after the last attempt | Message is now "Attempt 1: payment declined. Trying again…", and "Trying again" only shows when attempts remain |
| After a failed/expired order, released seats still looked "held for you" | Seats of a finished, released order are no longer drawn as yours |
| Going back to the flights page and clicking "Select seats" again started a second empty order, while the first one still held the seats | The browser remembers the unfinished order and offers "Continue booking" |
