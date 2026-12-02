package main

import (
	"context"
	"os"
	"path/filepath"
	"time"

	"github.com/clwsgruk/snapforge/internal/agent"
	"github.com/clwsgruk/snapforge/internal/operation"
	"github.com/clwsgruk/snapforge/internal/scan"
	"github.com/clwsgruk/snapforge/internal/triage"
	"github.com/clwsgruk/snapforge/internal/workerprocess"
	"github.com/spf13/cobra"
)

const classificationTimeout = 8 * time.Minute

type classificationFlags struct {
	job                                scan.ClassificationJob
	legacyController, legacyRepository string
	workspaceRoot, outputRoot          string
	githubOutput                       string
	setup                              agentSetupFlags
}

func newClassifyCommand(dependencies workerDependencies) *cobra.Command {
	var options classificationFlags

	cmd := &cobra.Command{
		Use: "classify", Short: "Classify a verified failed attempt with a read-only agent", Args: cobra.NoArgs,
		RunE: func(cmd *cobra.Command, _ []string) error {
			return options.run(cmd, dependencies)
		},
	}
	options.bind(cmd)
	cmd.AddCommand(newClaimedClassificationCommand(dependencies))

	return cmd
}

func (o *classificationFlags) bind(cmd *cobra.Command) {
	o.setup.bind(cmd)
	flags := cmd.Flags()
	flags.StringVar(&o.job.OperationID, "operation-id", "", "Published classification operation ID")
	flags.StringVar(&o.job.Subject.Repository, "target-repository", "", "Target repository")
	flags.StringVar(&o.job.Subject.FindingID, "finding-id", "", "Reserved finding ID")
	flags.StringVar(&o.job.Run.Repository, "run-repository", "", "Actions run repository (defaults to GITHUB_REPOSITORY)")
	flags.Int64Var(&o.job.Run.ID, "run-id", 0, "Actions run ID (defaults to GITHUB_RUN_ID)")
	flags.IntVar(&o.job.Run.Attempt, "run-attempt", 0, "Actions run attempt (defaults to GITHUB_RUN_ATTEMPT)")
	flags.StringVar(&o.workspaceRoot, "workspace-root", "", "Private checkout root")
	flags.StringVar(&o.outputRoot, "private-output-root", "", "Private agent output root")
	flags.StringVar(&o.job.Output, "output", "", "Public envelope path")
	flags.StringVar(&o.githubOutput, "github-output", "", "Actions output file (defaults to GITHUB_OUTPUT)")
	flags.StringVar(&o.legacyController, "controller", "", "Legacy controller repository flag")
	flags.StringVar(&o.legacyRepository, "repository", "", "Legacy target repository flag")

	for _, name := range []string{"controller", "repository"} {
		if err := flags.MarkHidden(name); err != nil {
			panic(err)
		}
	}

	cmd.MarkFlagsMutuallyExclusive("controller", "run-repository")
	cmd.MarkFlagsMutuallyExclusive("repository", "target-repository")
	cmd.MarkFlagsOneRequired("repository", "target-repository")
	requireFlags(cmd, "operation-id", "finding-id", "workspace-root", "private-output-root", "output")
}

func (o classificationFlags) run(cmd *cobra.Command, dependencies workerDependencies) error {
	flags := cmd.Flags()
	if flags.Changed("repository") {
		o.job.Subject.Repository = o.legacyRepository
	}

	if flags.Changed("controller") {
		o.job.Run.Repository = o.legacyController
	}

	o.job.Run.Workflow = operation.ClassificationWorkflow

	run, err := workerprocess.ResolveRun(o.job.Run, workerprocess.RunOverrides{
		Repository: flags.Changed("run-repository") || flags.Changed("controller"),
		ID:         flags.Changed("run-id"),
		Attempt:    flags.Changed("run-attempt"),
	})
	if err != nil {
		return err
	}

	o.job.Run = run
	o.job.GitHubOutput = githubOutputPath(cmd, o.githubOutput)

	if err := o.job.ValidateDispatch(); err != nil {
		return err
	}

	outcome, err := o.setup.outcome()
	if err != nil {
		return err
	}

	var classification *operation.ClassificationResult
	if outcome == "" {
		classification, outcome = o.classify(cmd.Context())
	}

	return o.job.Write(classification, outcome, dependencies.now())
}

func (o classificationFlags) classify(ctx context.Context) (*operation.ClassificationResult, operation.Outcome) {
	ctx, cancel := context.WithTimeout(ctx, classificationTimeout)
	defer cancel()

	client, dashboard, err := classificationDashboard(ctx, o.job.Run.Repository)
	if err != nil {
		return nil, operation.OutcomeWorkerError
	}

	return scan.New(client).ClassifyReserved(ctx, dashboard, o.job.OperationID, o.job.Subject, o.newClassifier)
}

func (o classificationFlags) newClassifier() (triage.Classifier, error) {
	profile, err := agent.NewOpenCodeProfile(agent.OpenCodeOptions{
		Image: os.Getenv("AGENT_IMAGE"), CredentialDirectory: o.outputRoot, Timeout: classificationTimeout,
	})
	if err != nil {
		return nil, err
	}

	return triage.AgentClassifier{
		Runner: agent.Docker{}, Profile: profile, WorkspaceRoot: o.workspaceRoot, OutputRoot: o.outputRoot,
		PrepareWorkspace: agent.PrepareClassificationCheckout,
	}, nil
}

// newClaimedClassificationCommand obtains the finding and subject from the same
// verified snapshot used for admission. Matrix inputs carry only the claim ID.
func newClaimedClassificationCommand(dependencies workerDependencies) *cobra.Command {
	var (
		id, directory string
		setup         agentSetupFlags
	)

	command := &cobra.Command{
		Use: "claimed", Short: "Classify one finding reserved by this monitor", Args: cobra.NoArgs,
		RunE: func(cmd *cobra.Command, _ []string) error {
			run, err := workerprocess.ResolveRun(operation.Run{Workflow: operation.MonitorWorkflow}, workerprocess.RunOverrides{})
			if err != nil {
				return err
			}

			client, err := dependencies.client()
			if err != nil {
				return err
			}

			ctx, cancel := context.WithTimeout(cmd.Context(), classificationTimeout)
			defer cancel()

			state, err := scan.ClassificationDashboard(ctx, client, run.Repository)
			if err != nil {
				return err
			}

			for _, claim := range state.Operations {
				if claim.ID != id || claim.Kind != operation.KindClassify || claim.Owner == nil || !claim.Owner.Owns(run) {
					continue
				}

				if claim.Status.Terminal() {
					return nil
				}

				job := scan.ClassificationJob{
					OperationID: id, Run: run, Subject: claim.Subject,
					Output: filepath.Join(directory, "public", "envelope.json"), GitHubOutput: os.Getenv("GITHUB_OUTPUT"),
				}
				runner := classificationFlags{workspaceRoot: filepath.Join(directory, "work"), outputRoot: filepath.Join(directory, "private")}

				outcome, err := setup.outcome()
				if err != nil {
					return err
				}

				var verdict *operation.ClassificationResult
				if outcome == "" {
					verdict, outcome = scan.New(client).ClassifyReserved(ctx, state, id, claim.Subject, runner.newClassifier)
				}

				return job.Write(verdict, outcome, dependencies.now())
			}

			return scan.ErrClassificationDispatch
		},
	}
	setup.bind(command)
	command.Flags().StringVar(&id, "operation-id", "", "Committed classification operation")
	command.Flags().StringVar(&directory, "work-dir", "", "Private job workspace")
	requireFlags(command, "work-dir", "operation-id")

	return command
}
