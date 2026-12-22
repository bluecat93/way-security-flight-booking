package shared

import (
	"os"
	"path/filepath"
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

// writeFile puts content in a temp file and returns its path.
func writeFile(t *testing.T, content string) string {
	t.Helper()
	path := filepath.Join(t.TempDir(), "config.json")
	require.NoError(t, os.WriteFile(path, []byte(content), 0o600))
	return path
}

func TestReadConfigFile(t *testing.T) {
	path := writeFile(t, `{"_comment": "ignored", "HOLD_DURATION": "2m", "PAYMENT_TEST_CODES": "true"}`)
	values, err := readConfigFile(path)
	require.NoError(t, err)
	assert.Equal(t, map[string]string{"HOLD_DURATION": "2m", "PAYMENT_TEST_CODES": "true"}, values)
}

func TestReadConfigFile_MissingFileIsFine(t *testing.T) {
	values, err := readConfigFile(filepath.Join(t.TempDir(), "nope.json"))
	require.NoError(t, err)
	assert.Nil(t, values)
}

func TestReadConfigFile_Errors(t *testing.T) {
	cases := map[string]string{
		"not JSON":          `HOLD_DURATION=2m`,
		"number not text":   `{"HOLD_DURATION": 2}`,
		"unknown setting":   `{"HOLD_DURATON": "2m"}`,
		"not a JSON object": `["HOLD_DURATION"]`,
	}
	for name, content := range cases {
		t.Run(name, func(t *testing.T) {
			_, err := readConfigFile(writeFile(t, content))
			assert.Error(t, err)
		})
	}
}

// The file's values are used, and an env var with the same name wins.
func TestConfigFile_EnvVarOverridesFile(t *testing.T) {
	file := map[string]string{"HOLD_DURATION": "2m", "PAYMENT_FAILURE_RATE": "0.5"}
	env := fakeEnv(map[string]string{"HOLD_DURATION": "30s"})
	cfg, err := loadConfig(withFile(env, file))
	require.NoError(t, err)
	assert.Equal(t, 30*time.Second, cfg.HoldDuration, "env var wins")
	assert.Equal(t, 0.5, cfg.PaymentFailureRate, "from the file")
	assert.Equal(t, "8080", cfg.APIPort, "default")
}

// The config.json in the repository loads and holds the assignment's values.
func TestRepositoryConfigFile(t *testing.T) {
	values, err := readConfigFile(filepath.Join("..", "..", DefaultConfigFile))
	require.NoError(t, err)
	require.NotNil(t, values, "backend/config.json should exist")
	cfg, err := loadConfig(withFile(fakeEnv(nil), values))
	require.NoError(t, err)
	assert.Equal(t, 15*time.Minute, cfg.HoldDuration)
	assert.Equal(t, 0.15, cfg.PaymentFailureRate)
	assert.False(t, cfg.PaymentTestCodes)
	assert.Equal(t, DefaultConfig(), cfg, "the file matches the built-in defaults")
}
