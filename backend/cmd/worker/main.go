// Command worker runs the Temporal worker: the process that actually executes
// our workflows and activities.
//
// How it fits together: the Temporal server stores workflow state and puts
// work on the "flight-booking" task queue. This worker polls that queue, runs
// the workflow and activity code, and reports results back. You can run
// several workers for scale; if one dies, Temporal hands its work to another.
//
// Run it from the backend folder:  go run ./cmd/worker [-config config.test.json]
// Settings come from config.json (or the file given with -config).
package main

import (
	"log/slog"
	"os"

	"go.temporal.io/sdk/client"
	"go.temporal.io/sdk/log"
	"go.temporal.io/sdk/worker"

	"flightbooking/internal/activities"
	"flightbooking/internal/shared"
	"flightbooking/internal/workflows"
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

	w := worker.New(c, shared.TaskQueue, worker.Options{})

	// Register the code this worker can run.
	w.RegisterWorkflow(workflows.FlightWorkflow)
	w.RegisterWorkflow(workflows.OrderWorkflow)
	w.RegisterActivity(&activities.Activities{
		Client: c, // HoldSeats uses it to send Updates to flight workflows
		Payment: activities.PaymentConfig{
			FailureRate: cfg.PaymentFailureRate,
			MinDelay:    cfg.PaymentMinDelay,
			MaxDelay:    cfg.PaymentMaxDelay,
			TestCodes:   cfg.PaymentTestCodes,
		},
	})

	logger.Info("Worker starting", "taskQueue", shared.TaskQueue, "temporal", cfg.TemporalAddress,
		"paymentFailureRate", cfg.PaymentFailureRate, "paymentTestCodes", cfg.PaymentTestCodes,
		"configFile", configFileName(configFile))

	// Run until Ctrl+C. In-flight work is handed back to Temporal on exit.
	if err := w.Run(worker.InterruptCh()); err != nil {
		logger.Error("Worker stopped with an error", "error", err)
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
