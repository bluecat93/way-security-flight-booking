package shared

import (
	"testing"
	"time"

	"github.com/stretchr/testify/assert"
	"github.com/stretchr/testify/require"
)

// fakeEnv turns a map into a getenv-style function for tests.
func fakeEnv(vals map[string]string) func(string) string {
	return func(k string) string { return vals[k] }
}

func TestLoadConfig_Defaults(t *testing.T) {
	cfg, err := loadConfig(fakeEnv(nil))
	require.NoError(t, err)
	assert.Equal(t, DefaultConfig(), cfg)
	assert.Equal(t, 15*time.Minute, cfg.HoldDuration)
	assert.Equal(t, 0.15, cfg.PaymentFailureRate)
	assert.Equal(t, "localhost:7233", cfg.TemporalAddress)
	assert.Equal(t, "8080", cfg.APIPort)
	assert.False(t, cfg.PaymentTestCodes, "test payment codes are off unless asked for")
}

func TestLoadConfig_Overrides(t *testing.T) {
	cfg, err := loadConfig(fakeEnv(map[string]string{
		"TEMPORAL_ADDRESS":     "temporal:7233",
		"API_PORT":             "9090",
		"HOLD_DURATION":        "30s",
		"PAYMENT_FAILURE_RATE": "1",
		"PAYMENT_MIN_DELAY":    "0s",
		"PAYMENT_MAX_DELAY":    "10ms",
		"PAYMENT_TEST_CODES":   "true",
	}))
	require.NoError(t, err)
	assert.Equal(t, "temporal:7233", cfg.TemporalAddress)
	assert.Equal(t, "9090", cfg.APIPort)
	assert.Equal(t, 30*time.Second, cfg.HoldDuration)
	assert.Equal(t, 1.0, cfg.PaymentFailureRate)
	assert.Equal(t, time.Duration(0), cfg.PaymentMinDelay)
	assert.Equal(t, 10*time.Millisecond, cfg.PaymentMaxDelay)
	assert.True(t, cfg.PaymentTestCodes)
}

func TestLoadConfig_InvalidValues(t *testing.T) {
	cases := map[string]map[string]string{
		"port not a number":   {"API_PORT": "abc"},
		"bad duration":        {"HOLD_DURATION": "15 minutes"},
		"zero hold":           {"HOLD_DURATION": "0s"},
		"negative hold":       {"HOLD_DURATION": "-1m"},
		"rate not a number":   {"PAYMENT_FAILURE_RATE": "high"},
		"rate above 1":        {"PAYMENT_FAILURE_RATE": "1.5"},
		"rate below 0":        {"PAYMENT_FAILURE_RATE": "-0.1"},
		"max delay below min": {"PAYMENT_MIN_DELAY": "2s", "PAYMENT_MAX_DELAY": "1s"},
		"bad min delay":       {"PAYMENT_MIN_DELAY": "soon"},
		"negative min delay":  {"PAYMENT_MIN_DELAY": "-1s"},
		"test codes not bool": {"PAYMENT_TEST_CODES": "maybe"},
	}
	for name, env := range cases {
		t.Run(name, func(t *testing.T) {
			_, err := loadConfig(fakeEnv(env))
			assert.Error(t, err)
		})
	}
}

func TestOrderStatus_IsTerminal(t *testing.T) {
	assert.False(t, OrderCreated.IsTerminal())
	assert.False(t, OrderSeatsHeld.IsTerminal())
	assert.False(t, OrderPaymentPending.IsTerminal())
	assert.True(t, OrderConfirmed.IsTerminal())
	assert.True(t, OrderExpired.IsTerminal())
	assert.True(t, OrderFailed.IsTerminal())
	assert.True(t, OrderCancelled.IsTerminal())
}

func TestWorkflowIDs(t *testing.T) {
	assert.Equal(t, "flight-FB101", FlightWorkflowID("FB101"))
	assert.Equal(t, "order-abc", OrderWorkflowID("abc"))
}
