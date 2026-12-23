package shared

import (
	"encoding/json"
	"errors"
	"flag"
	"fmt"
	"io/fs"
	"os"
	"slices"
	"strconv"
	"strings"
	"time"
)

// Config holds the app's settings. They come from one JSON config file
// (backend/config.json by default; choose another with -config). A setting
// that isn't in the file keeps its built-in default (DefaultConfig), so the
// app also runs with no config file at all.
//
// The spec's fixed rules (10 seconds per payment attempt, 3 attempts) are
// constants in names.go, not settings.
// See README, "Settings: config files".
type Config struct {
	TemporalAddress string // TEMPORAL_ADDRESS, used by server and worker
	APIPort         string // API_PORT, used by the REST server

	// HoldDuration is read by the REST server and passed into each
	// OrderWorkflow. config.test.json lowers it to 20s to test expiry quickly.
	HoldDuration time.Duration // HOLD_DURATION

	// Payment simulation, used by the worker's ProcessPayment activity.
	PaymentFailureRate float64       // PAYMENT_FAILURE_RATE, 0..1
	PaymentMinDelay    time.Duration // PAYMENT_MIN_DELAY
	PaymentMaxDelay    time.Duration // PAYMENT_MAX_DELAY

	// PaymentTestCodes turns on the magic payment codes 11111 / 00000 / 99999
	// (always succeeds / always declined / times out). Off by default, so a
	// normal run always goes through the real 15% simulation. Read by the
	// worker (to honour the codes) and the REST server (to tell the UI).
	PaymentTestCodes bool // PAYMENT_TEST_CODES
}

// DefaultConfig returns the settings used for anything the config file
// doesn't set: the assignment's values.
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

// DefaultConfigFile is the config file used when -config isn't given. The
// worker and the server are started from the backend folder, so this is
// backend/config.json.
const DefaultConfigFile = "config.json"

// configKeys are the setting names allowed in the config file. Anything
// else is a typo and is reported.
var configKeys = []string{
	"TEMPORAL_ADDRESS", "API_PORT", "HOLD_DURATION",
	"PAYMENT_FAILURE_RATE", "PAYMENT_MIN_DELAY", "PAYMENT_MAX_DELAY", "PAYMENT_TEST_CODES",
}

// LoadConfigFromFlags handles the -config command-line flag of the worker
// and the server and loads that file. It returns the settings and the file
// it used ("" if the default file doesn't exist).
func LoadConfigFromFlags() (Config, string, error) {
	path := flag.String("config", DefaultConfigFile, "settings file (JSON); without it, "+DefaultConfigFile+" or the built-in defaults")
	flag.Parse()
	chosen := false // did the user pass -config?
	flag.Visit(func(f *flag.Flag) { chosen = chosen || f.Name == "config" })
	return LoadConfig(*path, chosen)
}

// LoadConfig reads the settings from the file at path. If that file doesn't
// exist: when the user chose it (-config), that's an error; for the default
// file, the built-in defaults are used. It returns the file it used ("" if
// none).
func LoadConfig(path string, chosen bool) (Config, string, error) {
	values, err := readConfigFile(path)
	if err != nil {
		return Config{}, "", err
	}
	if values == nil {
		if chosen {
			return Config{}, "", fmt.Errorf("config file %s not found", path)
		}
		path = "" // no file: built-in defaults
	}
	cfg, err := loadConfig(func(key string) string { return values[key] })
	return cfg, path, err
}

// readConfigFile reads a JSON object of setting name → value, e.g.
// {"HOLD_DURATION": "15m"}. A missing file returns nil (the caller decides
// whether that's ok). Keys that start with "_" are comments and are ignored.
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

// loadConfig turns the file's text values into a Config, starting from the
// defaults and checking every value. get returns a setting's value, or ""
// if the file doesn't set it.
func loadConfig(get func(string) string) (Config, error) {
	cfg := DefaultConfig()

	if v := get("TEMPORAL_ADDRESS"); v != "" {
		cfg.TemporalAddress = v
	}
	if v := get("API_PORT"); v != "" {
		if _, err := strconv.Atoi(v); err != nil {
			return Config{}, fmt.Errorf("API_PORT must be a number, got %q", v)
		}
		cfg.APIPort = v
	}

	var err error
	if cfg.HoldDuration, err = durationSetting(get, "HOLD_DURATION", cfg.HoldDuration); err != nil {
		return Config{}, err
	}
	if cfg.PaymentMinDelay, err = durationSetting(get, "PAYMENT_MIN_DELAY", cfg.PaymentMinDelay); err != nil {
		return Config{}, err
	}
	if cfg.PaymentMaxDelay, err = durationSetting(get, "PAYMENT_MAX_DELAY", cfg.PaymentMaxDelay); err != nil {
		return Config{}, err
	}

	if v := get("PAYMENT_FAILURE_RATE"); v != "" {
		rate, err := strconv.ParseFloat(v, 64)
		if err != nil || rate < 0 || rate > 1 {
			return Config{}, fmt.Errorf("PAYMENT_FAILURE_RATE must be a number between 0 and 1, got %q", v)
		}
		cfg.PaymentFailureRate = rate
	}
	if v := get("PAYMENT_TEST_CODES"); v != "" {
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

// durationSetting parses a Go duration such as "15m", "30s" or "500ms".
func durationSetting(get func(string) string, name string, def time.Duration) (time.Duration, error) {
	v := get(name)
	if v == "" {
		return def, nil
	}
	d, err := time.ParseDuration(v)
	if err != nil {
		return 0, fmt.Errorf("%s must be a duration like 15m, 30s or 500ms, got %q", name, v)
	}
	return d, nil
}
