//go:build integration

// Package integration holds end-to-end tests that talk to the REAL running
// stack over HTTP: Temporal dev server + worker + REST server. They are
// skipped by a normal `go test ./...` because of the build tag above.
//
// Run the stack with the test settings (config.test.json: 20-second hold so
// the expiry test is quick, test payment codes on), then the tests. From the
// backend folder:
//
//	temporal server start-dev --db-filename temporal.db
//	.\bin\worker.exe -config config.test.json
//	.\bin\server.exe -config config.test.json
//	go test -tags integration -count=1 -v ./integration/...
package integration

import (
	"bytes"
	"encoding/json"
	"fmt"
	"net/http"
	"sync"
	"testing"
	"time"

	"github.com/stretchr/testify/assert"
	"github.com/stretchr/testify/require"
)

// ---------------------------------------------------------------------------
// Small HTTP client
// ---------------------------------------------------------------------------

// baseURL is the REST server started with config.test.json (API_PORT 8080).
const baseURL = "http://localhost:8080/api"

var httpClient = &http.Client{Timeout: 20 * time.Second}

type order struct {
	OrderID          string     `json:"orderId"`
	FlightID         string     `json:"flightId"`
	Status           string     `json:"status"`
	Seats            []string   `json:"seats"`
	HoldExpiresAt    *time.Time `json:"holdExpiresAt"`
	FailureReason    string     `json:"failureReason"`
	ConfirmationCode string     `json:"confirmationCode"`
	CreatedAt        time.Time  `json:"createdAt"`
	Payment          struct {
		Attempts    int    `json:"attempts"`
		MaxAttempts int    `json:"maxAttempts"`
		LastError   string `json:"lastError"`
	} `json:"payment"`
}

type apiErr struct {
	Error struct {
		Code    string `json:"code"`
		Message string `json:"message"`
		Details struct {
			Seats []string `json:"seats"`
		} `json:"details"`
	} `json:"error"`
}

// call sends a request and decodes the JSON response into out (if not nil).
// It returns the HTTP status code.
func call(t *testing.T, method, path string, body any, out any) int {
	t.Helper()
	var reader *bytes.Reader
	if body != nil {
		b, err := json.Marshal(body)
		require.NoError(t, err)
		reader = bytes.NewReader(b)
	} else {
		reader = bytes.NewReader(nil)
	}
	req, err := http.NewRequest(method, baseURL+path, reader)
	require.NoError(t, err)
	req.Header.Set("Content-Type", "application/json")
	resp, err := httpClient.Do(req)
	require.NoError(t, err, "is the stack running? (see the package comment)")
	defer resp.Body.Close()
	if out != nil {
		require.NoError(t, json.NewDecoder(resp.Body).Decode(out))
	}
	return resp.StatusCode
}

func createOrder(t *testing.T, flightID string) order {
	t.Helper()
	var o order
	require.Equal(t, http.StatusCreated, call(t, "POST", "/orders", map[string]string{"flightId": flightID}, &o))
	return o
}

func getOrder(t *testing.T, id string) order {
	t.Helper()
	var o order
	require.Equal(t, http.StatusOK, call(t, "GET", "/orders/"+id, nil, &o))
	return o
}

func setSeats(t *testing.T, id string, seats ...string) (int, apiErr) {
	t.Helper()
	var e apiErr
	if seats == nil {
		seats = []string{} // send [] (release all), not null
	}
	status := call(t, "PUT", "/orders/"+id+"/seats", map[string][]string{"seats": seats}, &e)
	return status, e
}

func pay(t *testing.T, id, code string) (int, apiErr) {
	t.Helper()
	var e apiErr
	status := call(t, "POST", "/orders/"+id+"/payment", map[string]string{"code": code}, &e)
	return status, e
}

func seatStatuses(t *testing.T, flightID string) map[string]string {
	t.Helper()
	var view struct {
		Seats []struct {
			SeatID string `json:"seatId"`
			Status string `json:"status"`
		} `json:"seats"`
	}
	require.Equal(t, http.StatusOK, call(t, "GET", "/flights/"+flightID+"/seats", nil, &view))
	m := map[string]string{}
	for _, s := range view.Seats {
		m[s.SeatID] = s.Status
	}
	return m
}

// waitFor polls the order until it reaches the wanted status or the time is up.
func waitFor(t *testing.T, id, status string, within time.Duration) order {
	t.Helper()
	deadline := time.Now().Add(within)
	for {
		o := getOrder(t, id)
		if o.Status == status {
			return o
		}
		if time.Now().After(deadline) {
			t.Fatalf("order %s: wanted status %s within %s, still %s", id, status, within, o.Status)
		}
		time.Sleep(250 * time.Millisecond)
	}
}

// ---------------------------------------------------------------------------
// Seat picking
//
// The dev server keeps state between runs, and confirmed seats stay booked,
// so tests can't hard-code seat IDs. claimSeats finds currently-free seats
// and remembers them so two tests in this run never pick the same ones.
// ---------------------------------------------------------------------------

var (
	claimMu sync.Mutex
	claimed = map[string]bool{} // "FB101/4A"
)

func claimSeats(t *testing.T, n int) (flightID string, seats []string) {
	t.Helper()
	claimMu.Lock()
	defer claimMu.Unlock()
	for _, f := range []string{"FB101", "FB202", "FB303"} {
		statuses := seatStatuses(t, f)
		var free []string
		for row := 10; row >= 1 && len(free) < n; row-- { // from the back: leaves the front for manual testing
			for _, letter := range []string{"A", "B", "C", "D", "E", "F"} {
				id := fmt.Sprintf("%d%s", row, letter)
				if statuses[id] == "available" && !claimed[f+"/"+id] && len(free) < n {
					free = append(free, id)
				}
			}
		}
		if len(free) == n {
			for _, s := range free {
				claimed[f+"/"+s] = true
			}
			return f, free
		}
	}
	t.Fatalf("no flight has %d free seats left; restart `temporal server start-dev` to reset all state", n)
	return "", nil
}

// ---------------------------------------------------------------------------
// Tests
// ---------------------------------------------------------------------------

func TestHealth(t *testing.T) {
	var body struct {
		Status              string `json:"status"`
		Temporal            string `json:"temporal"`
		HoldDurationSeconds int    `json:"holdDurationSeconds"`
		TestPaymentCodes    bool   `json:"testPaymentCodes"`
	}
	require.Equal(t, http.StatusOK, call(t, "GET", "/health", nil, &body))
	assert.Equal(t, "ok", body.Status)
	assert.Equal(t, "up", body.Temporal)
	assert.Equal(t, 20, body.HoldDurationSeconds, "config.test.json holds seats for 20 s")
	// The payment tests below use 00000 and 99999, so they need the codes on.
	assert.True(t, body.TestPaymentCodes, "start the worker and server with -config config.test.json")
}

// Happy path: hold seats, pay with the always-succeeds code, get confirmed.
func TestHappyPath(t *testing.T) {
	t.Parallel()
	flight, seats := claimSeats(t, 2)

	o := createOrder(t, flight)
	assert.Equal(t, "CREATED", o.Status)
	assert.NotNil(t, o.HoldExpiresAt, "the hold timer starts when the order is created")

	status, e := setSeats(t, o.OrderID, seats...)
	require.Equal(t, http.StatusOK, status, e.Error.Message)
	assert.Equal(t, "held", seatStatuses(t, flight)[seats[0]])

	status, _ = pay(t, o.OrderID, "11111")
	require.Equal(t, http.StatusAccepted, status)

	done := waitFor(t, o.OrderID, "CONFIRMED", 15*time.Second)
	assert.Regexp(t, `^FB-[0-9A-F]{6}$`, done.ConfirmationCode)
	assert.ElementsMatch(t, seats, done.Seats)
	assert.Nil(t, done.HoldExpiresAt)

	statuses := seatStatuses(t, flight)
	for _, s := range seats {
		assert.Equal(t, "booked", statuses[s], s)
	}

	// A confirmed order can't be changed any more.
	status, e = setSeats(t, o.OrderID, seats[0])
	assert.Equal(t, http.StatusConflict, status)
	assert.Equal(t, "INVALID_STATE", e.Error.Code)
}

// Several orders grab the same seat at the same moment: exactly one wins.
func TestRaceForTheSameSeat(t *testing.T) {
	t.Parallel()
	flight, seats := claimSeats(t, 1)
	const racers = 5

	orders := make([]order, racers)
	for i := range orders {
		orders[i] = createOrder(t, flight)
	}

	results := make([]int, racers)
	codes := make([]string, racers)
	var wg sync.WaitGroup
	start := make(chan struct{})
	for i := range orders {
		wg.Add(1)
		go func(i int) {
			defer wg.Done()
			<-start // release all goroutines together
			status, e := setSeats(t, orders[i].OrderID, seats[0])
			results[i], codes[i] = status, e.Error.Code
		}(i)
	}
	close(start)
	wg.Wait()

	winners := 0
	for i := range results {
		switch results[i] {
		case http.StatusOK:
			winners++
		case http.StatusConflict:
			assert.Equal(t, "SEAT_UNAVAILABLE", codes[i])
		default:
			t.Errorf("racer %d: unexpected status %d", i, results[i])
		}
	}
	assert.Equal(t, 1, winners, "exactly one order may hold the seat")
}

// A seat request is all-or-nothing, and conflicts name the taken seats.
func TestConflictIsAllOrNothing(t *testing.T) {
	t.Parallel()
	flight, seats := claimSeats(t, 2)

	first := createOrder(t, flight)
	status, _ := setSeats(t, first.OrderID, seats[0])
	require.Equal(t, http.StatusOK, status)

	second := createOrder(t, flight)
	status, e := setSeats(t, second.OrderID, seats[0], seats[1])
	assert.Equal(t, http.StatusConflict, status)
	assert.Equal(t, "SEAT_UNAVAILABLE", e.Error.Code)
	assert.Equal(t, []string{seats[0]}, e.Error.Details.Seats)

	// seats[1] was free but must NOT have been held by the failed request.
	assert.Equal(t, "available", seatStatuses(t, flight)[seats[1]])
	assert.Equal(t, "CREATED", getOrder(t, second.OrderID).Status)
}

// Changing seats frees the old ones for other people and restarts the timer.
func TestSeatChangeFreesOldSeatsAndResetsTimer(t *testing.T) {
	t.Parallel()
	flight, seats := claimSeats(t, 2)
	a, b := seats[0], seats[1]

	o := createOrder(t, flight)
	status, _ := setSeats(t, o.OrderID, a)
	require.Equal(t, http.StatusOK, status)
	firstExpiry := *getOrder(t, o.OrderID).HoldExpiresAt

	time.Sleep(1100 * time.Millisecond)
	status, _ = setSeats(t, o.OrderID, b)
	require.Equal(t, http.StatusOK, status)

	after := getOrder(t, o.OrderID)
	assert.Equal(t, []string{b}, after.Seats)
	assert.True(t, after.HoldExpiresAt.After(firstExpiry), "timer must restart on a seat change")

	statuses := seatStatuses(t, flight)
	assert.Equal(t, "available", statuses[a])
	assert.Equal(t, "held", statuses[b])

	// Someone else can now take the old seat.
	other := createOrder(t, flight)
	status, _ = setSeats(t, other.OrderID, a)
	assert.Equal(t, http.StatusOK, status)
}

// Clearing the selection releases every seat, the order goes back to
// CREATED, and it can't be paid until seats are picked again.
func TestClearingAllSeats(t *testing.T) {
	t.Parallel()
	flight, seats := claimSeats(t, 2)

	o := createOrder(t, flight)
	status, _ := setSeats(t, o.OrderID, seats...)
	require.Equal(t, http.StatusOK, status)

	status, _ = setSeats(t, o.OrderID)
	require.Equal(t, http.StatusOK, status)
	after := getOrder(t, o.OrderID)
	assert.Equal(t, "CREATED", after.Status)
	assert.Empty(t, after.Seats)
	assert.NotNil(t, after.HoldExpiresAt, "the timer keeps running")

	statuses := seatStatuses(t, flight)
	for _, s := range seats {
		assert.Equal(t, "available", statuses[s])
	}
	status, e := pay(t, o.OrderID, "11111")
	assert.Equal(t, http.StatusConflict, status)
	assert.Equal(t, "INVALID_STATE", e.Error.Code)
}

// Not paying in time: the order expires and the seats go back on sale.
func TestHoldExpires(t *testing.T) {
	t.Parallel()
	flight, seats := claimSeats(t, 1)

	o := createOrder(t, flight)
	status, _ := setSeats(t, o.OrderID, seats[0])
	require.Equal(t, http.StatusOK, status)

	held := getOrder(t, o.OrderID)
	wait := time.Until(*held.HoldExpiresAt)
	if wait > time.Minute {
		t.Skipf("server hold is %s; start the server with -config config.test.json to run this test", wait.Round(time.Second))
	}

	done := waitFor(t, o.OrderID, "EXPIRED", wait+10*time.Second)
	assert.Contains(t, done.FailureReason, "expired")
	assert.Equal(t, "available", seatStatuses(t, flight)[seats[0]])

	// Paying after expiry is refused cleanly.
	status, e := pay(t, o.OrderID, "11111")
	assert.Equal(t, http.StatusConflict, status)
	assert.Equal(t, "INVALID_STATE", e.Error.Code)
}

// The always-declined code uses up all 3 attempts. The order then FAILS
// with an indicative message, the seat goes back to the flight, and the
// order can't be paid any more.
func TestPaymentDeclinedThreeTimes_OrderFails(t *testing.T) {
	t.Parallel()
	flight, seats := claimSeats(t, 1)

	o := createOrder(t, flight)
	status, _ := setSeats(t, o.OrderID, seats[0])
	require.Equal(t, http.StatusOK, status)

	status, _ = pay(t, o.OrderID, "00000")
	require.Equal(t, http.StatusAccepted, status)

	failed := waitFor(t, o.OrderID, "FAILED", 20*time.Second)
	assert.Equal(t, 3, failed.Payment.Attempts)
	assert.Contains(t, failed.Payment.LastError, "declined")
	assert.Contains(t, failed.FailureReason, "Payment failed after 3 attempts")
	assert.Nil(t, failed.HoldExpiresAt)
	assert.Eventually(t, func() bool { return seatStatuses(t, flight)[seats[0]] == "available" },
		5*time.Second, 250*time.Millisecond, "the seat is released")

	status, e := pay(t, o.OrderID, "11111")
	assert.Equal(t, http.StatusConflict, status)
	assert.Equal(t, "INVALID_STATE", e.Error.Code)
	status, e = setSeats(t, o.OrderID, seats[0])
	assert.Equal(t, http.StatusConflict, status)
	assert.Equal(t, "INVALID_STATE", e.Error.Code)
}

// The never-answers code: each attempt times out after 10 s, 3 attempts,
// then the order FAILS and the seat is released.
func TestPaymentTimesOut(t *testing.T) {
	t.Parallel()
	flight, seats := claimSeats(t, 1)

	o := createOrder(t, flight)
	status, _ := setSeats(t, o.OrderID, seats[0])
	require.Equal(t, http.StatusOK, status)

	started := time.Now()
	status, _ = pay(t, o.OrderID, "99999")
	require.Equal(t, http.StatusAccepted, status)

	failed := waitFor(t, o.OrderID, "FAILED", 60*time.Second)
	took := time.Since(started)
	assert.Equal(t, 3, failed.Payment.Attempts)
	assert.Contains(t, failed.Payment.LastError, "no response within 10 seconds")
	assert.Contains(t, failed.FailureReason, "no response within 10 seconds")
	// 3 × 10 s timeouts + 2 × 1 s pauses ≈ 32 s.
	assert.Greater(t, took, 29*time.Second)
	assert.Less(t, took, 45*time.Second)
	assert.Eventually(t, func() bool { return seatStatuses(t, flight)[seats[0]] == "available" },
		5*time.Second, 250*time.Millisecond, "the seat is released")
}

// Bad input is rejected straight away and doesn't use up a payment attempt.
func TestInvalidInput(t *testing.T) {
	t.Parallel()
	flight, seats := claimSeats(t, 1)

	o := createOrder(t, flight)

	// Paying before any seats are held.
	status, e := pay(t, o.OrderID, "12345")
	assert.Equal(t, http.StatusConflict, status)
	assert.Equal(t, "INVALID_STATE", e.Error.Code)

	// Seats that don't exist on the plane.
	status, e = setSeats(t, o.OrderID, "99Z")
	assert.Equal(t, http.StatusBadRequest, status)
	assert.Equal(t, "INVALID_SEAT", e.Error.Code)

	status, _ = setSeats(t, o.OrderID, seats[0])
	require.Equal(t, http.StatusOK, status)

	for _, code := range []string{"123", "abcde", "123456", ""} {
		status, e = pay(t, o.OrderID, code)
		assert.Equal(t, http.StatusBadRequest, status, "code %q", code)
		assert.Equal(t, "INVALID_PAYMENT_CODE", e.Error.Code, "code %q", code)
	}
	after := getOrder(t, o.OrderID)
	assert.Equal(t, 0, after.Payment.Attempts, "format errors must not use an attempt")
	assert.Equal(t, "SEATS_HELD", after.Status)

	// Unknown flight / order.
	assert.Equal(t, http.StatusNotFound, call(t, "POST", "/orders", map[string]string{"flightId": "NOPE"}, nil))
	assert.Equal(t, http.StatusNotFound, call(t, "GET", "/orders/does-not-exist", nil, nil))
}
