// The snapforge command is the GitHub Actions worker. Each subcommand performs
// one job role and wires only the dependencies that role uses.
package main

import (
	"fmt"
	"io"
	"net/http"
	"os"
	"time"

	"github.com/clwsgruk/snapforge/internal/github"
	"github.com/clwsgruk/snapforge/internal/operation"
	"github.com/clwsgruk/snapforge/internal/scan"
	"github.com/clwsgruk/snapforge/internal/workerprocess"
	"github.com/spf13/cobra"
	"github.com/spf13/pflag"
)

func main() {
	command := newRootCommand()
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

func newRootCommand() *cobra.Command {
	return newRootCommandWithAPI(defaultGitAPIFactory)
}

func newRootCommandWithAPI(factory gitAPIFactory) *cobra.Command {
	return newRootCommandWithDependenciesAndAPI(defaultWorkerDependencies(), factory)
}

func newRootCommandWithDependencies(dependencies workerDependencies) *cobra.Command {
	return newRootCommandWithDependenciesAndAPI(dependencies, defaultGitAPIFactory)
}

func newRootCommandWithDependenciesAndAPI(dependencies workerDependencies, factory gitAPIFactory) *cobra.Command {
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
		newDispatchCommand(dependencies),
		newStateCommand(dependencies, factory),
		newRecoverCommand(dependencies),
		newServeGatewayCommand(),
		newAgentCommand(),
		newVersionCommand(),
	)

	legacyCommands := []*cobra.Command{
		newDiscoverCommand(dependencies), newReconcileCommand(dependencies),
		newSweepCommand(dependencies), newMeasureCommand(dependencies), newDecisionCommand(dependencies),
		newApplyCommand(dependencies), newValidateCommand(), newAgentGatewayCommand(),
		newPublishCommand(factory), newRouteRepairsCommand(), newStageRepairCommand(),
		newRouteAutomaticEffectsCommand(dependencies), newAutomaticApplyCommand(dependencies),
		newRouteClassificationsCommand(),
	}

	for _, legacy := range legacyCommands {
		legacy.Hidden = true
		root.AddCommand(legacy)
	}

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

// keepLegacyGroup accepts the previous flags on command names that now open
// a group. Child commands define their own flags.
func keepLegacyGroup(group, legacy *cobra.Command) *cobra.Command {
	group.Args = legacy.Args

	legacy.Flags().VisitAll(func(flag *pflag.Flag) {
		compatibilityFlag := *flag
		compatibilityFlag.Hidden = true
		compatibilityFlag.Annotations = nil
		group.Flags().AddFlag(&compatibilityFlag)
	})

	group.RunE = func(command *cobra.Command, args []string) error {
		if command.Flags().NFlag() == 0 {
			return command.Help()
		}

		command.Flags().Visit(func(flag *pflag.Flag) {
			if legacyFlag := legacy.Flags().Lookup(flag.Name); legacyFlag != nil {
				legacyFlag.Changed = true
			}
		})

		if err := legacy.ValidateRequiredFlags(); err != nil {
			return err
		}

		if err := legacy.ValidateFlagGroups(); err != nil {
			return err
		}

		return legacy.RunE(command, args)
	}

	return group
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
	newGitHub func(github.Options) (workerGitHub, error)
	now       func() time.Time
	transport http.RoundTripper
}

func defaultWorkerDependencies() workerDependencies {
	return workerDependencies{
		newGitHub: func(options github.Options) (workerGitHub, error) {
			return github.NewWithToken(options)
		},
		now: time.Now,
	}
}

func (d workerDependencies) withTransport(transport http.RoundTripper) workerDependencies {
	d.transport = transport

	return d
}

func (d workerDependencies) client() (workerGitHub, error) {
	return d.clientWithToken(os.Getenv("GITHUB_TOKEN"))
}

func (d workerDependencies) clientWithToken(token string) (workerGitHub, error) {
	client, err := d.newGitHub(github.Options{AuthToken: token, Transport: d.transport})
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

func nonNilNow(now func() time.Time) func() time.Time {
	if now == nil {
		return time.Now
	}

	return now
}
