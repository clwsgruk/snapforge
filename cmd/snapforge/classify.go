package main

import (
	"context"
	"os"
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
	job                                    scan.ClassificationJob
	legacyController, legacyRepository     string
	workspaceRoot, outputRoot              string
	agentNetwork, agentProvider            string
	githubOutput                           string
	sandboxOutcome, providerOutcome        string
	providerStatus                         string
	runnerUnavailable, providerUnavailable bool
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

	return cmd
}

func (o *classificationFlags) bind(cmd *cobra.Command) {
	flags := cmd.Flags()
	flags.StringVar(&o.job.OperationID, "operation-id", "", "Published classification operation ID")
	flags.StringVar(&o.job.Subject.Repository, "target-repository", "", "Target repository")
	flags.StringVar(&o.job.Subject.FindingID, "finding-id", "", "Reserved finding ID")
	flags.StringVar(&o.job.Run.Repository, "run-repository", "", "Actions run repository (defaults to GITHUB_REPOSITORY)")
	flags.Int64Var(&o.job.Run.ID, "run-id", 0, "Actions run ID (defaults to GITHUB_RUN_ID)")
	flags.IntVar(&o.job.Run.Attempt, "run-attempt", 0, "Actions run attempt (defaults to GITHUB_RUN_ATTEMPT)")
	flags.StringVar(&o.workspaceRoot, "workspace-root", "", "Private checkout root")
	flags.StringVar(&o.outputRoot, "private-output-root", "", "Private agent output root")
	flags.StringVar(&o.agentNetwork, "agent-network", "", "Isolated Docker network for the classification agent")
	flags.StringVar(&o.agentProvider, "agent-provider", "", "Isolated OpenRouter gateway base URL")
	flags.StringVar(&o.job.Output, "output", "", "Public envelope path")
	flags.StringVar(&o.githubOutput, "github-output", "", "Actions output file (defaults to GITHUB_OUTPUT)")
	flags.StringVar(&o.sandboxOutcome, "sandbox-outcome", "", "Actions sandbox installation step outcome")
	flags.StringVar(&o.providerOutcome, "provider-outcome", "", "Actions provider gateway step outcome")
	flags.StringVar(&o.providerStatus, "provider-status", "", "Provider gateway status (ready or provider-unavailable)")
	flags.BoolVar(&o.runnerUnavailable, "runner-unavailable", false, "Account for sandbox setup failure without invoking the agent")
	flags.BoolVar(&o.providerUnavailable, "provider-unavailable", false, "Account for missing provider access without invoking the agent")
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
	cmd.MarkFlagsRequiredTogether("sandbox-outcome", "provider-outcome", "provider-status")
	cmd.MarkFlagsMutuallyExclusive("sandbox-outcome", "runner-unavailable")
	cmd.MarkFlagsMutuallyExclusive("sandbox-outcome", "provider-unavailable")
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

	outcome, err := o.setupOutcome(cmd)
	if err != nil {
		return err
	}

	var classification *operation.ClassificationResult
	if outcome == "" {
		classification, outcome = o.classify(cmd.Context())
	}

	return o.job.Write(classification, outcome, dependencies.now())
}

func (o classificationFlags) setupOutcome(cmd *cobra.Command) (operation.Outcome, error) {
	switch {
	case cmd.Flags().Changed("sandbox-outcome"):
		return scan.ClassificationSetupOutcome(operation.StepOutcome(o.sandboxOutcome), operation.StepOutcome(o.providerOutcome), o.providerStatus)
	case o.providerUnavailable:
		return operation.OutcomeProviderUnavailable, nil
	case o.runnerUnavailable:
		return operation.OutcomeWorkerError, nil
	default:
		return "", nil
	}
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
		Image: os.Getenv("AGENT_IMAGE"), ProviderURL: o.agentProvider,
		Network: o.agentNetwork, Timeout: classificationTimeout,
	})
	if err != nil {
		return nil, err
	}

	profile.Environment["OPENCODE_DISABLE_MODELS_FETCH"] = "1"

	return triage.AgentClassifier{
		Runner: agent.Docker{}, Profile: profile, WorkspaceRoot: o.workspaceRoot, OutputRoot: o.outputRoot,
		PrepareWorkspace: agent.PrepareClassificationCheckout,
	}, nil
}
