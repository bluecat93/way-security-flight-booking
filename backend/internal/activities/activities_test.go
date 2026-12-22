package activities

import (
	"context"
	"errors"
	"testing"
	"time"

	"github.com/stretchr/testify/assert"
	"github.com/stretchr/testify/mock"
	"github.com/stretchr/testify/require"
	"go.temporal.io/sdk/client"
	"go.temporal.io/sdk/mocks"
	"go.temporal.io/sdk/temporal"
	"go.temporal.io/sdk/testsuite"

	"flightbooking/internal/shared"
)

// newEnv registers the activities in Temporal's activity test environment,
// which runs an activity like a worker would (context, logger, errors).
func newEnv(a *Activities) *testsuite.TestActivityEnvironment {
	var ts testsuite.WorkflowTestSuite
	env := ts.NewTestActivityEnvironment()
	env.RegisterActivity(a)
	return env
}

func errType(err error) string {
	var appErr *temporal.ApplicationError
	if errors.As(err, &appErr) {
		return appErr.Type()
	}
	return ""
}

// fixed returns a "random" function that always returns v.
func fixed(v float64) func() float64 { return func() float64 { return v } }

// fastPayment has tiny delays so tests run instantly.
var fastPayment = PaymentConfig{FailureRate: 0.15, MinDelay: 0, MaxDelay: 5 * time.Millisecond, SlowCodeDelay: 5 * time.Millisecond}

func pay(code string) shared.ProcessPaymentInput {
	return shared.ProcessPaymentInput{OrderID: "o1", Code: code, Attempt: 1}
}

// ---------------------------------------------------------------- payment

func TestProcessPayment_MagicCodes(t *testing.T) {
	// Even with a 100% failure rate, 11111 succeeds.
	a := &Activities{Payment: PaymentConfig{FailureRate: 1, TestCodes: true}, random: fixed(0)}
	_, err := newEnv(a).ExecuteActivity(a.ProcessPayment, pay(CodeAlwaysSucceeds))
	assert.NoError(t, err)

	// Even with a 0% failure rate, 00000 is declined.
	a = &Activities{Payment: PaymentConfig{FailureRate: 0, TestCodes: true}, random: fixed(0.99)}
	_, err = newEnv(a).ExecuteActivity(a.ProcessPayment, pay(CodeAlwaysDeclined))
	require.Error(t, err)
	assert.Equal(t, shared.ErrPaymentDeclined, errType(err))
}

// With test codes off (the default), the magic codes are ordinary codes:
// 11111 can be declined and 00000 can succeed, like any other code.
func TestProcessPayment_MagicCodesOffByDefault(t *testing.T) {
	a := &Activities{Payment: PaymentConfig{FailureRate: 0.15, MaxDelay: time.Millisecond}, random: fixed(0.10)}
	_, err := newEnv(a).ExecuteActivity(a.ProcessPayment, pay(CodeAlwaysSucceeds))
	assert.Equal(t, shared.ErrPaymentDeclined, errType(err), "11111 follows the 15% simulation")

	a = &Activities{Payment: PaymentConfig{FailureRate: 0.15, MaxDelay: time.Millisecond}, random: fixed(0.50)}
	_, err = newEnv(a).ExecuteActivity(a.ProcessPayment, pay(CodeAlwaysDeclined))
	assert.NoError(t, err, "00000 follows the 15% simulation")

	start := time.Now()
	_, err = newEnv(a).ExecuteActivity(a.ProcessPayment, pay(CodeAlwaysTimesOut))
	assert.NoError(t, err, "99999 doesn't hang")
	assert.Less(t, time.Since(start), time.Second)
}

func TestProcessPayment_FailureRate(t *testing.T) {
	// FailureRate 0: never declined.
	a := &Activities{Payment: PaymentConfig{FailureRate: 0, MaxDelay: time.Millisecond}, random: fixed(0)}
	_, err := newEnv(a).ExecuteActivity(a.ProcessPayment, pay("12345"))
	assert.NoError(t, err)

	// FailureRate 1: always declined.
	a = &Activities{Payment: PaymentConfig{FailureRate: 1, MaxDelay: time.Millisecond}, random: fixed(0.99)}
	_, err = newEnv(a).ExecuteActivity(a.ProcessPayment, pay("12345"))
	assert.Equal(t, shared.ErrPaymentDeclined, errType(err))

	// 15%: a draw of 0.10 is a decline, 0.20 is a success.
	a = &Activities{Payment: fastPayment, random: fixed(0.10)}
	_, err = newEnv(a).ExecuteActivity(a.ProcessPayment, pay("12345"))
	assert.Equal(t, shared.ErrPaymentDeclined, errType(err))

	a = &Activities{Payment: fastPayment, random: fixed(0.20)}
	_, err = newEnv(a).ExecuteActivity(a.ProcessPayment, pay("12345"))
	assert.NoError(t, err)
}

func TestProcessPayment_RealRandomnessIsRoughly15Percent(t *testing.T) {
	a := &Activities{Payment: PaymentConfig{FailureRate: 0.15}}
	env := newEnv(a)
	declines := 0
	const n = 2000
	for i := 0; i < n; i++ {
		if _, err := env.ExecuteActivity(a.ProcessPayment, pay("12345")); err != nil {
			declines++
		}
	}
	rate := float64(declines) / n
	assert.InDelta(t, 0.15, rate, 0.04, "decline rate %.3f", rate)
}

func TestProcessPayment_DelayStaysInRange(t *testing.T) {
	a := &Activities{Payment: PaymentConfig{MinDelay: 30 * time.Millisecond, MaxDelay: 40 * time.Millisecond}, random: fixed(0.5)}
	start := time.Now()
	_, err := newEnv(a).ExecuteActivity(a.ProcessPayment, pay("12345"))
	took := time.Since(start)
	require.NoError(t, err)
	assert.GreaterOrEqual(t, took, 30*time.Millisecond)
	assert.Less(t, took, 500*time.Millisecond)
}

func TestProcessPayment_SlowCodeHangsThenFails(t *testing.T) {
	cfg := fastPayment
	cfg.TestCodes = true
	a := &Activities{Payment: cfg}
	_, err := newEnv(a).ExecuteActivity(a.ProcessPayment, pay(CodeAlwaysTimesOut))
	assert.Error(t, err)
}

func TestSleep_StopsWhenContextIsCancelled(t *testing.T) {
	ctx, cancel := context.WithTimeout(context.Background(), 20*time.Millisecond)
	defer cancel()
	start := time.Now()
	err := sleep(ctx, 10*time.Second)
	assert.ErrorIs(t, err, context.DeadlineExceeded)
	assert.Less(t, time.Since(start), time.Second)
}

// ---------------------------------------------------------------- seats

// mockFlight makes a fake Temporal client whose hold-seats Update returns updErr.
func mockFlight(t *testing.T, updErr error) *mocks.Client {
	handle := &mocks.WorkflowUpdateHandle{}
	handle.On("Get", mock.Anything, mock.Anything).Return(updErr)

	c := &mocks.Client{}
	c.On("UpdateWorkflow", mock.Anything, mock.MatchedBy(func(o client.UpdateWorkflowOptions) bool {
		req, ok := o.Args[0].(shared.HoldSeatsRequest)
		return o.WorkflowID == "flight-FB101" &&
			o.UpdateName == shared.UpdateHoldSeats &&
			o.WaitForStage == client.WorkflowUpdateStageCompleted &&
			ok && req.OrderID == "o1" && len(req.SeatIDs) == 2
	})).Return(handle, nil)
	t.Cleanup(func() { c.AssertExpectations(t) })
	return c
}

var holdInput = shared.HoldSeatsActivityInput{FlightID: "FB101", OrderID: "o1", SeatIDs: []string{"1A", "1B"}}

func TestHoldSeats_Success(t *testing.T) {
	a := &Activities{Client: mockFlight(t, nil)}
	_, err := newEnv(a).ExecuteActivity(a.HoldSeats, holdInput)
	assert.NoError(t, err)
}

func TestHoldSeats_SeatUnavailableKeepsTypeAndDetails(t *testing.T) {
	flightErr := temporal.NewApplicationErrorWithOptions("seats 1A are no longer available", shared.ErrSeatUnavailable,
		temporal.ApplicationErrorOptions{NonRetryable: true, Details: []any{[]string{"1A"}}})
	a := &Activities{Client: mockFlight(t, flightErr)}
	_, err := newEnv(a).ExecuteActivity(a.HoldSeats, holdInput)

	var appErr *temporal.ApplicationError
	require.True(t, errors.As(err, &appErr))
	assert.Equal(t, shared.ErrSeatUnavailable, appErr.Type())
	assert.True(t, appErr.NonRetryable())
	var seats []string
	require.NoError(t, appErr.Details(&seats))
	assert.Equal(t, []string{"1A"}, seats)
}

func TestHoldSeats_InvalidSeatIsNonRetryable(t *testing.T) {
	a := &Activities{Client: mockFlight(t, temporal.NewApplicationError("bad seat", shared.ErrInvalidSeat))}
	_, err := newEnv(a).ExecuteActivity(a.HoldSeats, holdInput)
	var appErr *temporal.ApplicationError
	require.True(t, errors.As(err, &appErr))
	assert.Equal(t, shared.ErrInvalidSeat, appErr.Type())
	assert.True(t, appErr.NonRetryable())
}

func TestHoldSeats_OtherErrorsStayRetryable(t *testing.T) {
	a := &Activities{Client: mockFlight(t, errors.New("connection refused"))}
	_, err := newEnv(a).ExecuteActivity(a.HoldSeats, holdInput)
	require.Error(t, err)
	var appErr *temporal.ApplicationError
	if errors.As(err, &appErr) {
		assert.False(t, appErr.NonRetryable())
	}
}

// HeldSeats asks the flight (Query get-order-seats) which seats the order holds.
func TestHeldSeats(t *testing.T) {
	value := &mocks.Value{}
	value.On("Get", mock.Anything).Run(func(args mock.Arguments) {
		*args.Get(0).(*[]string) = []string{"1A", "1B"}
	}).Return(nil)
	c := &mocks.Client{}
	c.On("QueryWorkflow", mock.Anything, "flight-FB101", "", shared.QueryOrderSeats, "o1").Return(value, nil).Once()
	t.Cleanup(func() { c.AssertExpectations(t) })

	a := &Activities{Client: c}
	res, err := newEnv(a).ExecuteActivity(a.HeldSeats, shared.HeldSeatsInput{FlightID: "FB101", OrderID: "o1"})
	require.NoError(t, err)
	var seats []string
	require.NoError(t, res.Get(&seats))
	assert.Equal(t, []string{"1A", "1B"}, seats)
}

// ---------------------------------------------------------------- confirmation

func TestSendConfirmation(t *testing.T) {
	a := &Activities{}
	_, err := newEnv(a).ExecuteActivity(a.SendConfirmation, shared.SendConfirmationInput{
		OrderID: "o1", FlightID: "FB101", Seats: []string{"1A"}, ConfirmationCode: "FB-ABC123",
	})
	assert.NoError(t, err)
}
