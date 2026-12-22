package shared

import (
	"encoding/json"
	"errors"
	"fmt"
	"io/fs"
	"os"
	"slices"
	"strconv"
	"strings"
	"time"
)

// Config holds the app's settings. Each value comes from, in order of
// priority:
//
//  1. an environment variable (e.g. HOLD_DURATION=2m), for one-off changes
//     and the test scripts;
//  2. the config file, backend/config.json, which uses the same names;
//  3. the built-in default below.
//
// So the app also runs with no config file and no env vars at all.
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

// DefaultConfigFile is the config file read when CONFIG_FILE isn't set. The
// worker and the server are started from the backend folder, so this is
// backend/config.json.
const DefaultConfigFile = "config.json"

// configKeys are the setting names allowed in the config file (the same as
// the env var names). Anything else is a typo and is reported.
var configKeys = []string{
	"TEMPORAL_ADDRESS", "API_PORT", "HOLD_DURATION",
	"PAYMENT_FAILURE_RATE", "PAYMENT_MIN_DELAY", "PAYMENT_MAX_DELAY", "PAYMENT_TEST_CODES",
}

// LoadConfig reads the config file (CONFIG_FILE, or config.json) and the
// environment, and returns the settings plus the file it used ("" if none).
func LoadConfig() (Config, string, error) {
	path := os.Getenv("CONFIG_FILE")
	if path == "" {
		path = DefaultConfigFile
	}
	file, err := readConfigFile(path)
	if err != nil {
		return Config{}, "", err
	}
	if file == nil {
		path = "" // no file: defaults and env vars only
	}
	cfg, err := loadConfig(withFile(os.Getenv, file))
	return cfg, path, err
}

// readConfigFile reads a JSON object of setting name → value, e.g.
// {"HOLD_DURATION": "15m"}. A missing file is fine (returns nil). Keys that
// start with "_" are comments and are ignored.
func readConfigFile(path string) (map[string]string, error) {
	data, err := os.ReadFile(path)
	if errors.Is(err, fs.ErrNotExist) {
		return nil, nil
	}
	if err != nil {
		return nil, fmt.Errorf("can't read config file %s: %w", path, err)
	}
	var raw map[string]string
	if err := json.Unmarshal(data, &raw); err != nil {
		return nil, fmt.Errorf("config file %s must be a JSON object of text values, e.g. {\"HOLD_DURATION\": \"15m\"}: %w", path, err)
	}
	values := map[string]string{}
	for key, value := range raw {
		if strings.HasPrefix(key, "_") {
			continue // a comment
		}
		if !slices.Contains(configKeys, key) {
			return nil, fmt.Errorf("config file %s: unknown setting %q (known: %s)", path, key, strings.Join(configKeys, ", "))
		}
		values[key] = value
	}
	return values, nil
}

// withFile returns a lookup function that prefers the environment and falls
// back to the config file's value.
func withFile(getenv func(string) string, file map[string]string) func(string) string {
	return func(key string) string {
		if v := getenv(key); v != "" {
			return v
		}
		return file[key]
	}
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
