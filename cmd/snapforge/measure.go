package main

import (
	"fmt"
	"os"
	"strconv"
	"time"

	"github.com/clwsgruk/snapforge/internal/databranch"
	"github.com/clwsgruk/snapforge/internal/operation"
	"github.com/clwsgruk/snapforge/internal/workerprocess"
	"github.com/spf13/cobra"
)

func newMeasureCommand(dependencies workerDependencies) *cobra.Command {
	var (
		outputPath    string
		githubOutput  string
		cloneURL      string
		workDirectory string
		actions       *actionsContext
	)

	command := &cobra.Command{
		Use:   "measure",
		Short: "Record data-branch size and snapshot fetch metrics",
		Args:  cobra.NoArgs,
		RunE: func(command *cobra.Command, _ []string) error {
			run, err := actions.run(command)
			if err != nil {
				return err
			}

			result, measureErr := measureBranch(command, dependencies, databranch.MeasureRequest{
				Repository: run.Repository, CloneURL: cloneURL, WorkDirectory: workDirectory,
			})

			envelope := measureEnvelope(run, result, measureErr, nonNilNow(dependencies.now)())
			if err := writeCommandEnvelope(outputPath, envelope); err != nil {
				return err
			}

			if err := workerprocess.AppendGitHubOutputs(githubOutputPath(command, githubOutput), measureOutputs(result, envelope)); err != nil {
				return err
			}

			return measureErr
		},
	}

	command.Flags().StringVar(&outputPath, "output", "measure-envelope.json", "Terminal measure envelope path")
	command.Flags().StringVar(&githubOutput, "github-output", "", "Actions measurement output file (defaults to GITHUB_OUTPUT)")
	command.Flags().StringVar(&cloneURL, "clone-url", "", "Public data remote; defaults to the controller's GitHub URL")
	command.Flags().StringVar(&workDirectory, "work-dir", os.TempDir(), "Parent for the disposable bare data repository")
	actions = bindRunFlags(command, "measure.yml", "", 1)

	return command
}

func measureBranch(command *cobra.Command, dependencies workerDependencies, request databranch.MeasureRequest) (databranch.MeasureResult, error) {
	client, err := dependencies.client()
	if err != nil {
		return databranch.MeasureResult{}, err
	}

	result, err := databranch.NewMeasurer(client, nil, nonNilNow(dependencies.now)).Measure(command.Context(), request)
	if err != nil {
		return databranch.MeasureResult{}, fmt.Errorf("measure data branch: %w", err)
	}

	return result, nil
}

func measureEnvelope(run operation.Run, result databranch.MeasureResult, measureErr error, occurredAt time.Time) operation.Envelope {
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

func measureOutputs(result databranch.MeasureResult, envelope operation.Envelope) map[string]string {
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
