package shared

import (
	"fmt"
	"os"
	"strconv"
	"time"
)

// Config holds settings read from environment variables. Every field has a
// default, so the app runs with no env vars set at all.
// See PROJECT_PLAN.md, Section 4.6.
type Config struct {
	TemporalAddress string // TEMPORAL_ADDRESS, used by server and worker
	APIPort         string // API_PORT, used by the REST server

	// HoldDuration is read by the REST server and passed into each
	// OrderWorkflow. Lower it (e.g. HOLD_DURATION=30s) to test expiry quickly.
	HoldDuration time.Duration // HOLD_DURATION

	// Payment simulation, used by the worker's ProcessPayment activity.
	PaymentFailureRate float64       // PAYMENT_FAILURE_RATE, 0..1
	PaymentMinDelay    time.Duration // PAYMENT_MIN_DELAY
	PaymentMaxDelay    time.Duration // PAYMENT_MAX_DELAY

	// PaymentTestCodes turns on the magic payment codes 11111 / 00000 / 99999
	// (always succeeds / always declined / times out). Off by default, so a
	// normal run always goes through the real 15% simulation. Read by the
	// worker (to honour the codes) and the REST server (to tell the UI).
	PaymentTestCodes bool // PAYMENT_TEST_CODES=true
}

// DefaultConfig returns the settings used when no env vars are set.
func DefaultConfig() Config {
	return Config{
		TemporalAddress:    "localhost:7233",
		APIPort:            "8080",
		HoldDuration:       DefaultHoldDuration,
		PaymentFailureRate: 0.15,
		PaymentMinDelay:    500 * time.Millisecond,
		PaymentMaxDelay:    3 * time.Second,
	}
}

// LoadConfig reads settings from the process environment.
func LoadConfig() (Config, error) {
	return loadConfig(os.Getenv)
}

// loadConfig does the real work. It takes a lookup function instead of
// calling os.Getenv directly, so tests can pass fake values.
func loadConfig(getenv func(string) string) (Config, error) {
	cfg := DefaultConfig()

	if v := getenv("TEMPORAL_ADDRESS"); v != "" {
		cfg.TemporalAddress = v
	}
	if v := getenv("API_PORT"); v != "" {
		if _, err := strconv.Atoi(v); err != nil {
			return Config{}, fmt.Errorf("API_PORT must be a number, got %q", v)
		}
		cfg.APIPort = v
	}

	var err error
	if cfg.HoldDuration, err = durationEnv(getenv, "HOLD_DURATION", cfg.HoldDuration); err != nil {
		return Config{}, err
	}
	if cfg.PaymentMinDelay, err = durationEnv(getenv, "PAYMENT_MIN_DELAY", cfg.PaymentMinDelay); err != nil {
		return Config{}, err
	}
	if cfg.PaymentMaxDelay, err = durationEnv(getenv, "PAYMENT_MAX_DELAY", cfg.PaymentMaxDelay); err != nil {
		return Config{}, err
	}

	if v := getenv("PAYMENT_FAILURE_RATE"); v != "" {
		rate, err := strconv.ParseFloat(v, 64)
		if err != nil || rate < 0 || rate > 1 {
			return Config{}, fmt.Errorf("PAYMENT_FAILURE_RATE must be a number between 0 and 1, got %q", v)
		}
		cfg.PaymentFailureRate = rate
	}
	if v := getenv("PAYMENT_TEST_CODES"); v != "" {
		on, err := strconv.ParseBool(v)
		if err != nil {
			return Config{}, fmt.Errorf("PAYMENT_TEST_CODES must be true or false, got %q", v)
		}
		cfg.PaymentTestCodes = on
	}

	if cfg.HoldDuration <= 0 {
		return Config{}, fmt.Errorf("HOLD_DURATION must be positive, got %s", cfg.HoldDuration)
	}
	if cfg.PaymentMinDelay < 0 || cfg.PaymentMaxDelay < cfg.PaymentMinDelay {
		return Config{}, fmt.Errorf("need 0 <= PAYMENT_MIN_DELAY <= PAYMENT_MAX_DELAY, got %s and %s",
			cfg.PaymentMinDelay, cfg.PaymentMaxDelay)
	}
	return cfg, nil
}

// durationEnv parses a Go duration such as "15m", "30s" or "500ms".
func durationEnv(getenv func(string) string, name string, def time.Duration) (time.Duration, error) {
	v := getenv(name)
	if v == "" {
		return def, nil
	}
	d, err := time.ParseDuration(v)
	if err != nil {
		return 0, fmt.Errorf("%s must be a duration like 15m, 30s or 500ms, got %q", name, v)
	}
	return d, nil
}
