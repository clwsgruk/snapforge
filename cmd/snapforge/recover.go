package main

import (
	"context"
	"encoding/json"
	"fmt"
	"path/filepath"
	"strconv"
	"time"

	"github.com/clwsgruk/snapforge/internal/operation"
	"github.com/clwsgruk/snapforge/internal/sweep"
	"github.com/clwsgruk/snapforge/internal/workerprocess"
	"github.com/spf13/cobra"
)

func newSweepCommand(dependencies workerDependencies) *cobra.Command {
	return newRecoveryCommand(dependencies, true)
}

func newRecoverCommand(dependencies workerDependencies) *cobra.Command {
	return newRecoveryCommand(dependencies, false)
}

func newRecoveryCommand(dependencies workerDependencies, legacy bool) *cobra.Command {
	var (
		outputDirectory string
		summaryOutput   string
		githubOutput    string
		lookback        time.Duration
		actions         *actionsContext
	)

	name, directoryFlag, summaryFlag := "recover", "output-dir", "output"
	if legacy {
		name, directoryFlag, summaryFlag = "sweep", "output", "envelope-output"
	}

	command := &cobra.Command{
		Use:   name,
		Short: "Recover unreported worker outcomes",
		Args:  cobra.NoArgs,
		RunE: func(command *cobra.Command, _ []string) error {
			recorder, err := actions.run(command)
			if err != nil {
				return err
			}

			now := nonNilNow(dependencies.now)
			result, sweepErr := recoverOutstanding(command.Context(), dependencies, recorder, lookback, now())
			summary := sweep.Summary(recorder, result, sweepErr, now())

			for _, event := range result.Events {
				if err := workerprocess.WriteEnvelope(filepath.Join(outputDirectory, event.EventID, "envelope.json"), event); err != nil {
					return err
				}
			}

			if err := workerprocess.WriteEnvelope(summaryOutput, summary); err != nil {
				return err
			}

			if err := workerprocess.AppendGitHubOutputs(githubOutputPath(command, githubOutput), sweepOutputs(result, summary)); err != nil {
				return err
			}

			_ = workerprocess.AppendGitHubSummary(fmt.Sprintf("### Failure recovery\n\n"+
				"Outcome **%s**. Recovered **%d** operation envelopes.\n\n"+
				"Data head inspected `%s`.", summary.Outcome, len(result.Events), result.DashboardSHA)) // Summary attachment is best effort.

			return sweepErr
		},
	}

	command.Flags().StringVar(&outputDirectory, directoryFlag, "sweep-results", "Directory for one subdirectory per recovered envelope")
	command.Flags().StringVar(&summaryOutput, summaryFlag, "sweep-envelope.json", "Terminal recovery envelope")
	command.Flags().StringVar(&githubOutput, "github-output", "", "Actions upload matrix output file (defaults to GITHUB_OUTPUT)")
	command.Flags().DurationVar(&lookback, "lookback", 7*24*time.Hour, "Actions run discovery window, capped at seven days")
	actions = bindRunFlags(command, "sweep.yml", "", 1)

	return command
}

func recoverOutstanding(ctx context.Context, dependencies workerDependencies, recorder operation.Run, lookback time.Duration, now time.Time) (sweep.Result, error) {
	client, err := dependencies.client()
	if err != nil {
		return sweep.Result{}, err
	}

	result, err := sweep.NewSweeper(client, func() time.Time { return now }).Sweep(ctx, sweep.Request{
		Repository: recorder.Repository, Recorder: operation.Run{Repository: recorder.Repository, Workflow: recorder.Workflow, ID: recorder.ID, Attempt: recorder.Attempt}, Lookback: lookback,
	})
	if err != nil {
		return sweep.Result{}, fmt.Errorf("sweep outstanding operations: %w", err)
	}

	return result, nil
}

func sweepOutputs(result sweep.Result, summary operation.Envelope) map[string]string {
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

func newStateRecoverCommand(factory gitAPIFactory) *cobra.Command {
	var (
		options directPublisherFlags
		actions *actionsContext
	)

	command := &cobra.Command{
		Use: "recover", Short: "Publish provisional outcomes for abandoned owned operations", Args: cobra.NoArgs,
		RunE: func(command *cobra.Command, _ []string) error {
			run, err := actions.run(command)
			if err != nil {
				return err
			}

			if run.Workflow != operation.MaintenanceWorkflow || run.Repository != options.repository {
				return fmt.Errorf("%w: recovery requires the controller maintenance workflow", operation.ErrInvalid)
			}

			publisher, err := options.publisher(factory)
			if err != nil {
				return err
			}

			receipt, err := publisher.RecoverClaims(command.Context(), run.ID, run.Attempt)
			if err != nil {
				return err
			}

			// The Actions summary is best effort. The recovery receipt is durable.
			_ = workerprocess.AppendGitHubSummary(fmt.Sprintf("### Failure recovery\n\n"+
				"Recovered **%d** of **%d** outstanding operations. **%d** still await reconciliation.\n\n"+
				"Metadata lookups unavailable or inconsistent **%d**. Data head inspected `%s`.\n",
				len(receipt.EventIDs), receipt.Outstanding, receipt.Awaiting, receipt.LookupIssues, receipt.InspectedHead))

			return writePublicationOutputs(command, options.githubOutput, receipt, map[string]string{
				"commit-sha": receipt.CommitSHA, "recovered": strconv.Itoa(len(receipt.EventIDs)),
			}, nil)
		},
	}
	options.bind(command)
	actions = bindRunFlags(command, operation.MaintenanceWorkflow, "", 1)

	return command
}
