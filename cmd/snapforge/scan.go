package main

import (
	"errors"
	"fmt"
	"path/filepath"

	"github.com/clwsgruk/snapforge/internal/operation"
	"github.com/clwsgruk/snapforge/internal/scan"
	"github.com/clwsgruk/snapforge/internal/workerprocess"
	"github.com/spf13/cobra"
)

func newScanGroupCommand(dependencies workerDependencies) *cobra.Command {
	group := newCommandGroup("scan", "Pin inventory and collect repository observations")
	group.AddCommand(newScanPinCommand(dependencies), newScanObserveCommand(dependencies))

	return group
}

func newScanPinCommand(dependencies workerDependencies) *cobra.Command {
	var (
		request        scan.DiscoverRequest
		actions        *actionsContext
		workDir, input string
	)

	command := &cobra.Command{
		Use:   "pin",
		Short: "Write the immutable Tokenator inventory for this monitor run",
		Args:  cobra.NoArgs,
		RunE: func(command *cobra.Command, _ []string) error {
			run, err := actions.run(command)
			if err != nil {
				return err
			}

			request.RunID = run.ID

			usage := scan.RequestUsage{ResponseBytes: 8 << 20}
			defer usage.Report(command.ErrOrStderr())

			output := filepath.Join(workDir, "discovery", "inventory.json")

			if run.Attempt > 1 {
				client, err := dependencies.withTransport(&usage).client()
				if err != nil {
					return fmt.Errorf("%w: open inventory client: %w", scan.ErrInvalidInventory, err)
				}

				err = scan.RestoreInventory(command.Context(), run, input, output, client)
				if errors.Is(err, scan.ErrInventoryNotPublished) {
					missing := map[string]string{"inventory-missing": "true"}

					return errors.Join(err, workerprocess.AppendGitHubOutputs(workerprocess.OutputPath("", false), missing))
				}

				return err
			}

			if input != "" {
				return fmt.Errorf("%w: unexpected inventory input on the initial attempt", scan.ErrInvalidInventory)
			}

			open := func() (scan.InventoryReader, error) {
				return dependencies.withTransport(&usage).client()
			}

			return scan.PinInventory(command.Context(), request, output, open, nonNilNow(dependencies.now))
		},
	}
	flags := command.Flags()
	flags.StringVar(&workDir, "work-dir", "", "Job directory for the discovery artifact")
	flags.StringVar(&input, "inventory-input", "", "Original Actions inventory to use if the signed run inventory is absent")
	flags.StringVar(&request.TokenatorRepository, "tokenator-repository", scan.DefaultTokenatorRepository, "Tokenator source repository")
	flags.StringVar(&request.TokenatorPath, "tokenator-path", scan.DefaultTokenatorPath, "Tokenator file on the default branch")

	actions = bindRunFlags(command, operation.MonitorWorkflow, "", 1)
	requireFlags(command, "work-dir")

	return command
}

func newScanObserveCommand(dependencies workerDependencies) *cobra.Command {
	var (
		job                 scan.ObserveJob
		actions             *actionsContext
		workDir, pinOutcome string
	)

	command := &cobra.Command{
		Use:   "observe",
		Short: "Collect and classify the pinned inventory in one scan result",
		Args:  cobra.NoArgs,
		RunE: func(command *cobra.Command, _ []string) error {
			run, err := actions.run(command)
			if err != nil {
				return err
			}

			job.Run = run
			job.PinOutcome = operation.StepOutcome(pinOutcome)
			job.Inventory = filepath.Join(workDir, "discovery", "inventory.json")
			job.OutputDir = filepath.Join(workDir, "scan")
			job.GitHubOutput = githubOutputPath(command, job.GitHubOutput)

			usage := scan.RequestUsage{ResponseBytes: 8 << 20}
			defer usage.Report(command.ErrOrStderr())

			open := func() (scan.Gateway, error) {
				return dependencies.withTransport(&usage).client()
			}

			return job.RunJob(command.Context(), open, nonNilNow(dependencies.now))
		},
	}
	flags := command.Flags()
	flags.StringVar(&workDir, "work-dir", "", "Job directory for discovery and scan artifacts")
	flags.StringVar(&pinOutcome, "pin-outcome", "", "Outcome of the immutable inventory upload or restore step")
	flags.StringVar(&job.RequestID, "request-id", "", "Stable dashboard scan request identity")
	flags.StringVar(&job.GitHubOutput, "github-output", "", "Actions output file (defaults to GITHUB_OUTPUT)")

	actions = bindRunFlags(command, operation.MonitorWorkflow, "", 1)
	requireFlags(command, "work-dir", "pin-outcome")

	return command
}
