// The snapforge command is the GitHub Actions worker. Each subcommand performs
// one job role and wires only the dependencies that role uses.
package main

import (
	"fmt"
	"io"
	"net/http"
	"os"
	"time"

	"github.com/clwsgruk/snapforge/internal/action"
	"github.com/clwsgruk/snapforge/internal/github"
	"github.com/clwsgruk/snapforge/internal/ledger"
	"github.com/clwsgruk/snapforge/internal/operation"
	"github.com/clwsgruk/snapforge/internal/scan"
	"github.com/clwsgruk/snapforge/internal/workerprocess"
	"github.com/spf13/cobra"
)

func main() {
	command := newRootCommand(workerDependencies{})
	command.SetArgs(os.Args[1:])

	err := command.Execute()
	if err != nil {
		reportError(os.Stderr, err)
		os.Exit(1)
	}
}

func reportError(writer io.Writer, err error) {
	_, _ = fmt.Fprintln(writer, operation.Diagnostic(err.Error())) // Process exit is already decided; stderr reporting is best effort.
}

func newRootCommand(dependencies workerDependencies) *cobra.Command {
	if dependencies.now == nil {
		dependencies.now = time.Now
	}

	if dependencies.newGitHub == nil {
		dependencies.newGitHub = func(opts github.Options) (workerGitHub, error) { return github.NewWithToken(opts) }
	}

	if dependencies.newTarget == nil {
		dependencies.newTarget = func(opts github.Options) (action.GitHub, error) { return github.NewWithToken(opts) }
	}

	if dependencies.newPublisher == nil {
		dependencies.newPublisher = ledger.NewGitAPI
	}

	root := &cobra.Command{
		Use:           "snapforge",
		Short:         "Run Snapforge GitHub Actions jobs",
		SilenceErrors: true,
		SilenceUsage:  true,
		Args:          cobra.NoArgs,
		RunE:          showCommandHelp,
	}

	root.CompletionOptions.DisableDefaultCmd = true
	root.SetHelpCommand(newHelpCommand())
	root.AddCommand(
		newScanGroupCommand(dependencies),
		newClassifyCommand(dependencies),
		newRepairGroupCommand(dependencies),
		newActionCommand(dependencies),
		newStateCommand(dependencies),
		newAgentCommand(),
		newVersionCommand(),
	)

	return root
}

func newCommandGroup(use, short string) *cobra.Command {
	return &cobra.Command{
		Use:   use,
		Short: short,
		Args:  cobra.NoArgs,
		RunE:  showCommandHelp,
	}
}

type actionsContext struct {
	values operation.Run
}

func bindRunFlags(cmd *cobra.Command, workflowDefault, repositoryDefault string, attemptDefault int) *actionsContext {
	ac := &actionsContext{}
	flags := cmd.Flags()
	flags.StringVar(&ac.values.Repository, "run-repository", repositoryDefault, "Actions run repository (defaults to GITHUB_REPOSITORY)")
	flags.StringVar(&ac.values.Workflow, "workflow", workflowDefault, "Producer workflow file name")
	flags.Int64Var(&ac.values.ID, "run-id", 0, "Actions run ID (defaults to GITHUB_RUN_ID)")
	flags.IntVar(&ac.values.Attempt, "run-attempt", attemptDefault, "Actions run attempt (defaults to GITHUB_RUN_ATTEMPT)")
	flags.Int64Var(&ac.values.JobID, "job-id", 0, "Actions job ID, when known")

	return ac
}

func (ac *actionsContext) run(cmd *cobra.Command) (operation.Run, error) {
	flags := cmd.Flags()

	return workerprocess.ResolveRun(ac.values, workerprocess.RunOverrides{
		Repository: flags.Changed("run-repository"),
		ID:         flags.Changed("run-id"),
		Attempt:    flags.Changed("run-attempt"),
	})
}

func githubOutputPath(cmd *cobra.Command, explicitPath string) string {
	return workerprocess.OutputPath(explicitPath, cmd.Flags().Changed("github-output"))
}

type workerGitHub interface {
	scan.Gateway
	scan.InventoryReader
}

type workerDependencies struct {
	newGitHub    func(github.Options) (workerGitHub, error)
	now          func() time.Time
	newTarget    func(github.Options) (action.GitHub, error)
	newPublisher gitAPIFactory
}

func (d workerDependencies) client(transport http.RoundTripper) (workerGitHub, error) {
	client, err := d.newGitHub(github.Options{AuthToken: os.Getenv("GITHUB_TOKEN"), Transport: transport})
	if err != nil {
		return nil, fmt.Errorf("initialise GitHub client: %w", err)
	}

	return client, nil
}

func requireFlags(command *cobra.Command, names ...string) {
	for _, name := range names {
		if err := command.MarkFlagRequired(name); err != nil {
			panic(err) // The flag was declared immediately above; absence is a programmer error.
		}
	}
}
