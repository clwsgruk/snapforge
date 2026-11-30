package main

import (
	"encoding/json"
	"fmt"
	"os"
	"path/filepath"
	"strconv"
	"strings"
	"time"

	"github.com/clwsgruk/snapforge/internal/features/collection"
	"github.com/clwsgruk/snapforge/internal/features/recovery"
	"github.com/clwsgruk/snapforge/internal/operation"
	"github.com/spf13/cobra"
)

func newSweepCommand(dependencies workerDependencies) *cobra.Command {
	var (
		outputDirectory string
		summaryOutput   string
		githubOutput    string
		repository      string
		workflow        string
		lookback        time.Duration
		runAttempt      int
		runID           int64
		jobID           int64
	)

	command := &cobra.Command{
		Use:   "sweep",
		Short: "Recover unreported worker outcomes",
		Args:  cobra.NoArgs,
		RunE: func(command *cobra.Command, _ []string) error {
			recorder := operation.Run{Repository: repository, Workflow: workflow, ID: runID, Attempt: runAttempt, JobID: jobID}
			now := nonNilNow(dependencies.now)
			result, sweepErr := recoverOutstanding(command, dependencies, recorder, lookback, now())
			summary := sweepSummary(recorder, result, sweepErr, now())

			for _, event := range result.Events {
				if err := writeCommandEnvelope(filepath.Join(outputDirectory, event.EventID, "envelope.json"), event); err != nil {
					return err
				}
			}

			if err := writeCommandEnvelope(summaryOutput, summary); err != nil {
				return err
			}

			if err := appendGitHubOutputs(githubOutput, sweepOutputs(result, summary)); err != nil {
				return err
			}

			return sweepErr
		},
	}

	command.Flags().StringVar(&outputDirectory, "output", "sweep-results", "Directory for one subdirectory per recovered envelope")
	command.Flags().StringVar(&summaryOutput, "envelope-output", "sweep-envelope.json", "The sweep's own terminal envelope")
	command.Flags().StringVar(&githubOutput, "github-output", "", "Actions GITHUB_OUTPUT file for the upload matrix")
	command.Flags().StringVar(&repository, "run-repository", os.Getenv("GITHUB_REPOSITORY"), "Controller repository as owner/name")
	command.Flags().StringVar(&workflow, "workflow", "sweep.yml", "Recording workflow file name")
	command.Flags().DurationVar(&lookback, "lookback", 7*24*time.Hour, "Actions run discovery window, capped at seven days")
	command.Flags().IntVar(&runAttempt, "run-attempt", 1, "Recording sweep run attempt")
	command.Flags().Int64Var(&runID, "run-id", 0, "Recording sweep run ID")
	command.Flags().Int64Var(&jobID, "job-id", 0, "Actions job ID, when known")
	requireFlags(command, "run-id")

	return command
}

func recoverOutstanding(command *cobra.Command, dependencies workerDependencies, recorder operation.Run, lookback time.Duration, now time.Time) (recovery.SweepResult, error) {
	client, err := dependencies.client()
	if err != nil {
		return recovery.SweepResult{}, err
	}

	result, err := recovery.NewSweeper(client, func() time.Time { return now }).Sweep(command.Context(), recovery.SweepRequest{
		Repository: recorder.Repository, Recorder: operation.Run{Repository: recorder.Repository, Workflow: recorder.Workflow, ID: recorder.ID, Attempt: recorder.Attempt}, Lookback: lookback,
	})
	if err != nil {
		return recovery.SweepResult{}, fmt.Errorf("sweep outstanding operations: %w", err)
	}

	return result, nil
}

func sweepSummary(recorder operation.Run, result recovery.SweepResult, sweepErr error, occurredAt time.Time) operation.Envelope {
	expected := operation.Expected{
		OperationID: fmt.Sprintf("op-sweep-%d", recorder.ID), Kind: operation.KindSweep, Run: recorder,
		RecordedBy: &recorder, StepOutcome: operation.StepSuccess, OccurredAt: occurredAt,
	}
	if sweepErr != nil {
		expected.StepOutcome = operation.StepFailure

		return operation.FailureRecord(expected, sweepErr)
	}

	reason := fmt.Sprintf("Checked %d outstanding operations; recorded %d recovered outcomes; %d await reconciliation; data head %s",
		result.Outstanding, len(result.Events), result.Awaiting, result.DashboardSHA)
	if len(result.TruncatedWorkflows) > 0 {
		reason += "; run discovery reached its page limit for " + strings.Join(result.TruncatedWorkflows, ", ")
	}

	if result.LookupIssues > 0 {
		reason += fmt.Sprintf("; %d unavailable or mismatched metadata lookups (%s)", result.LookupIssues, strings.Join(result.LookupDiagnostics, ", "))
	}

	return operation.Envelope{
		SchemaVersion: operation.SchemaVersion, EventID: fmt.Sprintf("evt-sweep-%d-%d", recorder.ID, recorder.Attempt),
		OperationID: expected.OperationID, Kind: operation.KindSweep, Run: &recorder, RecordedBy: &recorder,
		Status: operation.StatusSucceeded, Outcome: operation.OutcomeCompleted, OccurredAt: occurredAt,
		Reason: operation.Diagnostic(reason),
	}
}

func sweepOutputs(result recovery.SweepResult, summary operation.Envelope) map[string]string {
	type upload struct {
		EventID string `json:"event_id"`
	}

	matrix := struct {
		Include []upload `json:"include"`
	}{Include: make([]upload, 0, len(result.Events))}
	for _, event := range result.Events {
		matrix.Include = append(matrix.Include, upload{EventID: event.EventID})
	}

	encoded, err := json.Marshal(matrix)
	if err != nil {
		panic(err) // The matrix contains only validated identifier strings.
	}

	return map[string]string{
		"count": strconv.Itoa(len(result.Events)), "matrix": string(encoded),
		"summary-event-id": summary.EventID, "data-sha": result.DashboardSHA,
	}
}

func writeCommandEnvelope(path string, envelope operation.Envelope) error {
	data, err := collection.EncodeEnvelope(envelope)
	if err != nil {
		return err
	}

	if err := writeWorkerFile(path, data); err != nil {
		return fmt.Errorf("write %s envelope: %w", envelope.EventID, err)
	}

	return nil
}
