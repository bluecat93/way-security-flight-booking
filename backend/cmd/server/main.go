// Command server runs the REST API that the web app talks to.
//
// On startup it makes sure every flight has its FlightWorkflow running, then
// serves the API on API_PORT (default 8080).
//
// Run it from the backend folder:  go run ./cmd/server [-config config.test.json]
// Settings come from config.json (or the file given with -config).
package main

import (
	"context"
	"errors"
	"log/slog"
	"net/http"
	"os"
	"os/signal"
	"time"

	"go.temporal.io/sdk/client"
	"go.temporal.io/sdk/log"

	"flightbooking/internal/api"
	"flightbooking/internal/shared"
)

func main() {
	logger := slog.New(slog.NewTextHandler(os.Stdout, &slog.HandlerOptions{Level: slog.LevelInfo}))

	cfg, configFile, err := shared.LoadConfigFromFlags()
	if err != nil {
		logger.Error("Invalid configuration", "error", err)
		os.Exit(1)
	}

	c, err := client.Dial(client.Options{
		HostPort: cfg.TemporalAddress,
		Logger:   log.NewStructuredLogger(logger),
	})
	if err != nil {
		logger.Error("Can't connect to Temporal. Is `temporal server start-dev` running?",
			"address", cfg.TemporalAddress, "error", err)
		os.Exit(1)
	}
	defer c.Close()

	startCtx, cancel := context.WithTimeout(context.Background(), 30*time.Second)
	err = api.EnsureFlightWorkflows(startCtx, c, logger)
	cancel()
	if err != nil {
		logger.Error("Could not start the flight workflows", "error", err)
		os.Exit(1)
	}

	rest := api.NewServer(c, cfg.HoldDuration, logger)
	rest.TestPaymentCodes = cfg.PaymentTestCodes

	srv := &http.Server{
		Addr:              ":" + cfg.APIPort,
		Handler:           rest.Handler(),
		ReadHeaderTimeout: 5 * time.Second,
	}

	// Stop cleanly on Ctrl+C: finish in-flight requests, then exit.
	stop := make(chan os.Signal, 1)
	signal.Notify(stop, os.Interrupt)
	go func() {
		<-stop
		logger.Info("Shutting down")
		ctx, cancel := context.WithTimeout(context.Background(), 10*time.Second)
		defer cancel()
		_ = srv.Shutdown(ctx)
	}()

	logger.Info("REST API listening", "url", "http://localhost:"+cfg.APIPort+"/api", "holdDuration", cfg.HoldDuration,
		"paymentTestCodes", cfg.PaymentTestCodes, "configFile", configFileName(configFile))
	if err := srv.ListenAndServe(); err != nil && !errors.Is(err, http.ErrServerClosed) {
		logger.Error("Server error", "error", err)
		os.Exit(1)
	}
}

// configFileName is what the start-up log shows for the config file.
func configFileName(path string) string {
	if path == "" {
		return "none (built-in defaults)"
	}
	return path
}
