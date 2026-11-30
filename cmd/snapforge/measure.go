package main

import (
	"fmt"
	"os"
	"strconv"
	"time"

	"github.com/clwsgruk/snapforge/internal/features/measurement"
	"github.com/clwsgruk/snapforge/internal/operation"
	"github.com/spf13/cobra"
)

func newMeasureCommand(dependencies workerDependencies) *cobra.Command {
	var (
		outputPath    string
		githubOutput  string
		repository    string
		cloneURL      string
		workDirectory string
		workflow      string
		runAttempt    int
		runID         int64
		jobID         int64
	)

	command := &cobra.Command{
		Use:   "measure",
		Short: "Record data-branch size and snapshot fetch metrics",
		Args:  cobra.NoArgs,
		RunE: func(command *cobra.Command, _ []string) error {
			run := operation.Run{Repository: repository, Workflow: workflow, ID: runID, Attempt: runAttempt, JobID: jobID}
			result, measureErr := measureBranch(command, dependencies, measurement.Request{
				Repository: repository, CloneURL: cloneURL, WorkDirectory: workDirectory,
			})

			envelope := measureEnvelope(run, result, measureErr, nonNilNow(dependencies.now)())
			if err := writeCommandEnvelope(outputPath, envelope); err != nil {
				return err
			}

			if err := appendGitHubOutputs(githubOutput, measureOutputs(result, envelope)); err != nil {
				return err
			}

			return measureErr
		},
	}

	command.Flags().StringVar(&outputPath, "output", "measure-envelope.json", "Terminal measure envelope path")
	command.Flags().StringVar(&githubOutput, "github-output", "", "Actions GITHUB_OUTPUT file for measurement metadata")
	command.Flags().StringVar(&repository, "run-repository", os.Getenv("GITHUB_REPOSITORY"), "Controller repository as owner/name")
	command.Flags().StringVar(&cloneURL, "clone-url", "", "Public data remote; defaults to the controller's GitHub URL")
	command.Flags().StringVar(&workDirectory, "work-dir", os.TempDir(), "Parent for the disposable bare data repository")
	command.Flags().StringVar(&workflow, "workflow", "measure.yml", "Measure workflow file name")
	command.Flags().IntVar(&runAttempt, "run-attempt", 1, "Measure workflow run attempt")
	command.Flags().Int64Var(&runID, "run-id", 0, "Measure workflow run ID")
	command.Flags().Int64Var(&jobID, "job-id", 0, "Actions job ID, when known")
	requireFlags(command, "run-id")

	return command
}

func measureBranch(command *cobra.Command, dependencies workerDependencies, request measurement.Request) (measurement.Result, error) {
	client, err := dependencies.client()
	if err != nil {
		return measurement.Result{}, err
	}

	result, err := measurement.New(client, nil, nonNilNow(dependencies.now)).Measure(command.Context(), request)
	if err != nil {
		return measurement.Result{}, fmt.Errorf("measure data branch: %w", err)
	}

	return result, nil
}

func measureEnvelope(run operation.Run, result measurement.Result, measureErr error, occurredAt time.Time) operation.Envelope {
	expected := operation.Expected{
		OperationID: fmt.Sprintf("op-measure-%d", run.ID), Kind: operation.KindMeasure, Run: run,
		StepOutcome: operation.StepSuccess, OccurredAt: occurredAt,
	}
	if measureErr != nil {
		expected.StepOutcome = operation.StepFailure

		return operation.FailureRecord(expected, measureErr)
	}

	return operation.Envelope{
		SchemaVersion: operation.SchemaVersion, EventID: fmt.Sprintf("evt-measure-%d-%d", run.ID, run.Attempt),
		OperationID: expected.OperationID, Kind: operation.KindMeasure, Run: &run,
		Status: operation.StatusSucceeded, Outcome: operation.OutcomeCompleted, OccurredAt: occurredAt,
		Reason:  fmt.Sprintf("Measured data head %s: %d files, %d commits, %d reachable bytes", result.HeadSHA, result.Measure.FileCount, result.Measure.CommitCount, result.Measure.ReachableHistoryBytes),
		Measure: &result.Measure,
	}
}

func measureOutputs(result measurement.Result, envelope operation.Envelope) map[string]string {
	return map[string]string{
		"event-id": envelope.EventID, "data-sha": result.HeadSHA,
		"tree-bytes":              strconv.FormatInt(result.Measure.TreeBytes, 10),
		"dashboard-bytes":         strconv.FormatInt(result.Measure.DashboardBytes, 10),
		"reachable-history-bytes": strconv.FormatInt(result.Measure.ReachableHistoryBytes, 10),
		"weekly-growth-bytes":     strconv.FormatInt(result.Measure.WeeklyGrowthBytes, 10),
		"snapshot-over-limit":     strconv.FormatBool(result.Measure.SnapshotOverThreshold()),
		"history-over-limit":      strconv.FormatBool(result.Measure.HistoryOverThreshold()),
	}
}
