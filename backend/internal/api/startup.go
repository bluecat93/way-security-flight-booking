package api

import (
	"context"
	"fmt"
	"log/slog"

	enumspb "go.temporal.io/api/enums/v1"
	"go.temporal.io/sdk/client"

	"flightbooking/internal/flights"
	"flightbooking/internal/shared"
	"flightbooking/internal/workflows"
)

// EnsureFlightWorkflows starts one FlightWorkflow per flight in the catalog.
//
// It is safe to call on every server start: with the conflict policy
// USE_EXISTING, Temporal simply returns the already-running workflow
// instead of starting a second one, so seat state is never reset.
func EnsureFlightWorkflows(ctx context.Context, tc TemporalClient, logger *slog.Logger) error {
	for _, f := range flights.All() {
		run, err := tc.ExecuteWorkflow(ctx, client.StartWorkflowOptions{
			ID:                       shared.FlightWorkflowID(f.ID),
			TaskQueue:                shared.TaskQueue,
			WorkflowIDConflictPolicy: enumspb.WORKFLOW_ID_CONFLICT_POLICY_USE_EXISTING,
		}, workflows.FlightWorkflow, shared.FlightWorkflowInput{Flight: f})
		if err != nil {
			return fmt.Errorf("start flight workflow for %s: %w", f.ID, err)
		}
		logger.Info("Flight workflow ready", "flightId", f.ID, "workflowId", run.GetID(), "runId", run.GetRunID())
	}
	return nil
}
