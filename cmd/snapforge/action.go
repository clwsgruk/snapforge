package main

import (
	"context"
	"errors"
	"fmt"
	"os"
	"path/filepath"
	"strconv"
	"time"

	"github.com/clwsgruk/snapforge/internal/action"
	"github.com/clwsgruk/snapforge/internal/operation"
	"github.com/clwsgruk/snapforge/internal/snapshot"
	"github.com/clwsgruk/snapforge/internal/workerprocess"
	"github.com/spf13/cobra"
)

var (
	errTargetCapability = errors.New("target GitHub client does not support guarded effects")
	errActionController = errors.New("controller repository must be owner/name")
	errAutomaticRun     = errors.New("automatic effects require a valid controller Actions run")
	errDirectActionRun  = errors.New("untrusted producer workflow, event, or triggering actor for action")
)

func newActionCommand(dependencies workerDependencies) *cobra.Command {
	command := newCommandGroup("action", "Decide or apply a bound dashboard action")
	command.Long = `Decide or apply a bound dashboard action.

The prepare phase writes a private job-local request. The decide, plan-apply,
apply, normalize-decision and normalize-apply phases require --request.
By default the workers write envelope-raw.json under --work-dir. The normalizers
read that raw envelope and write envelope.json under --work-dir. Their
--github-output flag defaults to the GITHUB_OUTPUT environment variable.`
	command.AddCommand(
		newActionPrepareCommand(),
		newDirectActionCommand(dependencies, false),
		newDirectActionCommand(dependencies, true),
		newActionPlanCommand(dependencies),
		newOperatorActionCommand(dependencies, operation.KindDecision, false),
		newOperatorActionCommand(dependencies, operation.KindApply, false),
		newOperatorActionCommand(dependencies, operation.KindDecision, true),
		newOperatorActionCommand(dependencies, operation.KindApply, true),
		newAutomaticActionCommand(dependencies, "admit-automatic", "Check a published automatic effect reservation", true, false),
		newAutomaticActionCommand(dependencies, "apply-automatic", "Perform an admitted automatic effect", false, false),
		newAutomaticActionCommand(dependencies, "reconcile-automatic", "Read existing evidence for an automatic effect", false, true),
	)

	return command
}

func newActionPrepareCommand() *cobra.Command {
	var kind, output string

	command := &cobra.Command{
		Use: "prepare", Short: "Write a private, bound operator request", Args: cobra.NoArgs,
		Long: `Write a private, bound operator request from workflow dispatch variables.

Reads SNAPFORGE_OPERATION_ID, SNAPFORGE_REQUEST_ID, SNAPFORGE_ACTION,
SNAPFORGE_SUBJECT_ID, SNAPFORGE_EXPECTED_BINDING, SNAPFORGE_GUIDANCE,
SNAPFORGE_ACTOR, SNAPFORGE_REPOSITORY, SNAPFORGE_FINDING_ID,
SNAPFORGE_PROPOSAL_ID, SNAPFORGE_ACTION_ID, SNAPFORGE_PARENT_OPERATION_ID
and SNAPFORGE_RETRY_OF.`,
		RunE: func(_ *cobra.Command, _ []string) error {
			return action.WriteOperatorRequest(output, operatorRequestFromEnvironment(), operation.Kind(kind))
		},
	}
	command.Flags().StringVar(&kind, "kind", "", "Request kind (decision or apply)")
	command.Flags().StringVar(&output, "output", "", "Private request file")
	requireFlags(command, "kind", "output")

	return command
}

func operatorRequestFromEnvironment() action.OperatorRequest {
	return action.OperatorRequest{
		OperationID: os.Getenv("SNAPFORGE_OPERATION_ID"), RequestID: os.Getenv("SNAPFORGE_REQUEST_ID"),
		Action: operation.Action(os.Getenv("SNAPFORGE_ACTION")), SubjectID: os.Getenv("SNAPFORGE_SUBJECT_ID"),
		ExpectedBinding: os.Getenv("SNAPFORGE_EXPECTED_BINDING"), Guidance: os.Getenv("SNAPFORGE_GUIDANCE"),
		Actor: os.Getenv("SNAPFORGE_ACTOR"),
		Subject: operation.Subject{
			Repository: os.Getenv("SNAPFORGE_REPOSITORY"), FindingID: os.Getenv("SNAPFORGE_FINDING_ID"),
			ProposalID: os.Getenv("SNAPFORGE_PROPOSAL_ID"), ActionID: os.Getenv("SNAPFORGE_ACTION_ID"),
		},
		Lineage: operation.Lineage{
			ParentOperationID: os.Getenv("SNAPFORGE_PARENT_OPERATION_ID"), RetryOf: os.Getenv("SNAPFORGE_RETRY_OF"),
		},
	}
}

func newActionPlanCommand(dependencies workerDependencies) *cobra.Command {
	var requestPath, applyID, controller, githubOutput string

	defaultController := os.Getenv("GITHUB_REPOSITORY")
	if defaultController == "" {
		defaultController = "clwsgruk/snapforge"
	}

	command := &cobra.Command{
		Use: "plan-apply", Short: "Check whether a published operator effect is due", Args: cobra.NoArgs,
		RunE: func(cmd *cobra.Command, _ []string) error {
			if !operation.ValidRepository(controller) {
				return errActionController
			}

			request, err := action.ReadOperatorRequest(requestPath, operation.KindDecision)
			if err != nil {
				return err
			}

			client, err := dependencies.client()
			if err != nil {
				return err
			}

			dashboard, err := action.ReadTrustedDashboard(cmd.Context(), client, controller, "refs/heads/data")
			if err != nil {
				return err
			}

			due, err := action.PlanApply(dashboard, request, applyID)
			if err != nil {
				return err
			}

			return workerprocess.AppendGitHubOutputs(githubOutputPath(cmd, githubOutput), map[string]string{"due": strconv.FormatBool(due)})
		},
	}
	command.Flags().StringVar(&requestPath, "request", "", "Versioned decision request file")
	command.Flags().StringVar(&applyID, "operation-id", "", "Reserved apply operation identity")
	command.Flags().StringVar(&controller, "controller-repository", defaultController, "Controller repository containing the data branch (defaults to GITHUB_REPOSITORY when set)")
	command.Flags().StringVar(&githubOutput, "github-output", "", "Actions step output path (defaults to GITHUB_OUTPUT)")
	requireFlags(command, "request", "operation-id")

	return command
}

func newOperatorActionCommand(dependencies workerDependencies, kind operation.Kind, normalize bool) *cobra.Command {
	var options operatorCommandOptions

	var actions *actionsContext

	var requestPath, workDir string

	use, short := "decide", "Evaluate a bound operator decision"
	if kind == operation.KindApply {
		use, short = "apply", "Perform one bound and credential-gated target effect"
	}

	if normalize {
		use, short = "normalize-"+string(kind), "Normalize a prior "+string(kind)+" result"
	}

	command := &cobra.Command{
		Use: use, Short: short, Args: cobra.NoArgs,
		RunE: func(command *cobra.Command, _ []string) error {
			request, err := action.ReadOperatorRequest(requestPath, kind)
			if err != nil {
				return err
			}

			options.request = request

			run, err := actions.run(command)
			if err != nil {
				return err
			}

			if err := action.ValidateOperatorRun(run, kind); err != nil {
				return err
			}

			options.run = run
			options.setArtifactPaths(command, workDir, normalize)

			return runOperator(command.Context(), dependencies, options, kind, normalize)
		},
	}
	flags := command.Flags()
	flags.StringVar(&requestPath, "request", "", "Versioned operator action request (required)")
	flags.StringVar(&workDir, "work-dir", ".", "Directory for the raw and normalized envelopes")
	flags.StringVar(&options.outputPath, "output", "", "Override the envelope output path")

	actions = bindRunFlags(command, action.OperatorWorkflow, "clwsgruk/snapforge", 1)

	if normalize {
		flags.StringVar(&options.inputPath, "input", "", "Override the raw envelope input path")
		flags.StringVar(&options.githubOutput, "github-output", "", "Actions step output path (defaults to GITHUB_OUTPUT)")
		flags.StringVar(&options.stepOutcome, "step-outcome", "", "Observed Actions worker step outcome")
	} else {
		flags.StringVar(&options.controller, "controller-repository", "clwsgruk/snapforge", "Controller repository containing the data branch")
		flags.StringVar(&options.stateRef, "state-ref", "refs/heads/data", "Publisher-owned data ref")
	}

	requireFlags(command, "request")

	return command
}

func (o *operatorCommandOptions) setArtifactPaths(cmd *cobra.Command, workDir string, normalize bool) {
	if !cmd.Flags().Changed("output") {
		name := "envelope-raw.json"
		if normalize {
			name = "envelope.json"
		}

		o.outputPath = filepath.Join(workDir, name)
	}

	if !normalize {
		return
	}

	if !cmd.Flags().Changed("input") {
		o.inputPath = filepath.Join(workDir, "envelope-raw.json")
	}

	o.githubOutput = githubOutputPath(cmd, o.githubOutput)
}

func newDecisionCommand(dependencies workerDependencies) *cobra.Command {
	return newLegacyOperatorCommand(dependencies, "decision", "Bind an operator decision to the current data-branch action", operation.KindDecision)
}

func newApplyCommand(dependencies workerDependencies) *cobra.Command {
	return newLegacyOperatorCommand(dependencies, "apply", "Perform one bound and credential-gated target effect", operation.KindApply)
}

func newLegacyOperatorCommand(dependencies workerDependencies, use, short string, kind operation.Kind) *cobra.Command {
	var options operatorCommandOptions

	command := &cobra.Command{
		Use: use, Short: short, Args: cobra.NoArgs,
		RunE: func(command *cobra.Command, _ []string) error {
			options.request.Action = operation.Action(options.legacyAction)

			return runOperator(command.Context(), dependencies, options, kind, options.normalize)
		},
	}
	options.flags(command, kind)

	return command
}

func runOperator(ctx context.Context, dependencies workerDependencies, options operatorCommandOptions, kind operation.Kind, normalize bool) error {
	if normalize {
		return action.NormalizeWorkerEnvelope(action.NormalizationInput{
			Request: options.request, Kind: kind, Run: options.run, StepOutcome: operation.StepOutcome(options.stepOutcome),
			RawPath: options.inputPath, EnvelopePath: options.outputPath, GitHubOutput: options.githubOutput,
		}, dependencies.now)
	}

	client, err := dependencies.client()
	if err != nil {
		return err
	}

	refresh := func(ctx context.Context) (snapshot.Dashboard, error) {
		return action.ReadTrustedDashboard(ctx, client, options.controller, options.stateRef)
	}

	dashboard, err := refresh(ctx)
	if err != nil {
		return err
	}

	input := options.decisionRequest(dependencies.now)
	if kind == operation.KindDecision {
		envelope, err := action.Evaluate(dashboard, input)
		if err != nil {
			return fmt.Errorf("evaluate operator decision: %w", err)
		}

		return action.WriteWorkerEnvelope(options.outputPath, envelope)
	}

	target, err := actionTarget(dependencies)
	if err != nil {
		return err
	}

	request := action.Request{
		OperationID: input.OperationID, RequestID: input.RequestID, Action: input.Action,
		SubjectID: input.SubjectID, ExpectedBinding: input.ExpectedBinding, Actor: input.Actor,
		Subject: input.Subject, Lineage: input.Lineage, Run: input.Run, OccurredAt: input.OccurredAt,
	}

	envelope, err := action.ApplyWithApprovalRecheck(ctx, dashboard, request, target, refresh, dependencies.now)
	if err != nil {
		return fmt.Errorf("execute guarded apply: %w", err)
	}

	return action.WriteWorkerEnvelope(options.outputPath, envelope)
}

func actionTarget(dependencies workerDependencies) (action.GitHub, error) {
	token := os.Getenv("SNAPFORGE_TARGET_PAT")
	if token == "" {
		return nil, nil
	}

	targetClient, err := dependencies.clientWithToken(token)
	if err != nil {
		return nil, err
	}

	target, ok := targetClient.(action.GitHub)
	if !ok {
		return nil, errTargetCapability
	}

	return target, nil
}

type operatorCommandOptions struct {
	request                             action.OperatorRequest
	run                                 operation.Run
	controller, stateRef, legacyAction  string
	outputPath, inputPath, githubOutput string
	stepOutcome                         string
	normalize                           bool
}

func (o *operatorCommandOptions) flags(command *cobra.Command, kind operation.Kind) {
	command.Flags().StringVar(&o.request.OperationID, "operation-id", "", "Deterministic request operation identity")
	command.Flags().StringVar(&o.request.RequestID, "request-id", "", "Stable operator request identity")
	command.Flags().StringVar(&o.legacyAction, "action", "", "Allowlisted operator action")
	command.Flags().StringVar(&o.request.SubjectID, "subject-id", "", "Pending action or operation identity")
	command.Flags().StringVar(&o.request.Subject.ActionID, "action-id", "", "Bound pending action identity")
	command.Flags().StringVar(&o.request.ExpectedBinding, "expected-binding", "", "Expected pending-action binding hash")
	command.Flags().StringVar(&o.request.Guidance, "guidance", "", "Redacted operator revision guidance")
	command.Flags().StringVar(&o.request.Actor, "actor", operation.OperatorActor, "Server-verified human operator")
	command.Flags().StringVar(&o.request.Subject.Repository, "repository", "", "Target repository")
	command.Flags().StringVar(&o.request.Subject.FindingID, "finding-id", "", "Bound finding identity")
	command.Flags().StringVar(&o.request.Subject.ProposalID, "proposal-id", "", "Bound proposal identity")
	command.Flags().StringVar(&o.request.Lineage.ParentOperationID, "parent-operation-id", "", "Parent operation identity")
	command.Flags().StringVar(&o.request.Lineage.RetryOf, "retry-of", "", "Retried operation identity")
	command.Flags().StringVar(&o.controller, "controller-repository", "clwsgruk/snapforge", "Controller repository containing the data branch")
	command.Flags().StringVar(&o.stateRef, "state-ref", "refs/heads/data", "Publisher-owned data ref")
	command.Flags().StringVar(&o.run.Repository, "run-repository", "clwsgruk/snapforge", "Controller Actions run repository")
	command.Flags().StringVar(&o.run.Workflow, "workflow", string(kind)+".yml", "Producer workflow file name")
	command.Flags().Int64Var(&o.run.ID, "run-id", 0, "Controller workflow run ID")
	command.Flags().IntVar(&o.run.Attempt, "run-attempt", 1, "Controller workflow run attempt")
	command.Flags().Int64Var(&o.run.JobID, "job-id", 0, "Controller Actions job ID, when known")
	command.Flags().StringVar(&o.outputPath, "output", "envelope.json", "Normalized operation envelope output")
	command.Flags().StringVar(&o.inputPath, "input", "envelope-raw.json", "Unnormalized worker envelope input")
	command.Flags().StringVar(&o.githubOutput, "github-output", "", "GitHub step output file")
	command.Flags().StringVar(&o.stepOutcome, "step-outcome", "", "Observed Actions worker step outcome")
	command.Flags().BoolVar(&o.normalize, "normalize", false, "Normalize a prior worker result without GitHub access")
	requireFlags(command, "operation-id", "request-id", "action", "subject-id", "repository", "run-id")
}

func (o operatorCommandOptions) decisionRequest(now func() time.Time) action.DecisionRequest {
	r := o.request

	return action.DecisionRequest{
		OperationID: r.OperationID, RequestID: r.RequestID, Action: r.Action, SubjectID: r.SubjectID,
		ExpectedBinding: r.ExpectedBinding, Guidance: r.Guidance, Actor: r.Actor,
		Subject: r.Subject, Lineage: r.Lineage, Run: o.run, OccurredAt: now().UTC(),
	}
}

func newAutomaticApplyCommand(dependencies workerDependencies) *cobra.Command {
	return newAutomaticActionCommand(dependencies, "auto-apply", "Admit or perform one bound automatic effect", false, false)
}

func newAutomaticActionCommand(dependencies workerDependencies, use, short string, admit, reconcileOnly bool) *cobra.Command {
	var operationID, title, output, githubOutput, workDir string

	legacy := use == "auto-apply"

	command := &cobra.Command{
		Use: use, Short: short, Args: cobra.NoArgs,
		RunE: func(cmd *cobra.Command, _ []string) error {
			if !legacy {
				if !cmd.Flags().Changed("output") {
					output = filepath.Join(workDir, "envelope.json")
				}

				githubOutput = githubOutputPath(cmd, githubOutput)
			}

			return runAutomatic(cmd.Context(), dependencies, automaticOptions{
				operationID: operationID, title: title, output: output, githubOutput: githubOutput,
				admit: admit, reconcileOnly: reconcileOnly,
			})
		},
	}
	command.Flags().StringVar(&operationID, "operation-id", "", "Reserved automatic operation ID")
	command.Flags().StringVar(&title, "run-name", "", "Exact workflow dispatch binding")
	command.Flags().StringVar(&output, "output", "envelope.json", "Admission or outcome envelope file")
	command.Flags().StringVar(&githubOutput, "github-output", "", "Actions outputs file")

	if legacy {
		command.Flags().BoolVar(&reconcileOnly, "reconcile-only", false, "Read existing effect evidence without issuing a target write")
		command.Flags().BoolVar(&admit, "admit", false, "Plan an admission without using a target credential")
	} else {
		command.Flags().StringVar(&workDir, "work-dir", ".", "Directory for the admission or outcome envelope")
	}

	requireFlags(command, "operation-id", "run-name")

	return command
}

type automaticOptions struct {
	operationID, title, output, githubOutput string
	admit, reconcileOnly                     bool
}

func runAutomatic(ctx context.Context, dependencies workerDependencies, options automaticOptions) error {
	binding, err := operation.ParseAutomaticEffectRunName(options.title)
	if err != nil {
		return err
	}

	if binding.OperationID != options.operationID {
		return errAutomaticRun
	}

	run, err := automaticRun(operation.AutomaticEffectWorkflow)
	if err != nil {
		return err
	}

	client, err := dependencies.client()
	if err != nil {
		return err
	}

	dashboard, err := action.ReadTrustedDashboard(ctx, client, run.Repository, "refs/heads/data")
	if err != nil {
		return err
	}

	if options.admit {
		event, mode, err := action.PlanAutomatic(dashboard, binding, run, dependencies.now())
		if err != nil {
			return err
		}

		return action.WriteAutomaticOutput(event, mode, options.output, options.githubOutput)
	}

	target, err := actionTarget(dependencies)
	if err != nil {
		return err
	}

	event, err := action.ExecuteAutomatic(ctx, dashboard, binding, run, dependencies.now(), target, options.reconcileOnly)
	if err != nil {
		return err
	}

	return action.WriteAutomaticOutput(event, "", options.output, options.githubOutput)
}

func automaticRun(workflow string) (operation.Run, error) {
	run, err := workerprocess.ResolveRun(operation.Run{Workflow: workflow}, workerprocess.RunOverrides{})
	if err != nil || run.Repository != "clwsgruk/snapforge" {
		return operation.Run{}, errAutomaticRun
	}

	return run, nil
}

func newDirectActionCommand(dependencies workerDependencies, effect bool) *cobra.Command {
	var id, workDir, githubOutput string

	use, short := "evaluate", "Evaluate the authenticated operator dispatch"
	if effect {
		use, short = "execute", "Perform or reconcile one committed target effect"
	}

	command := &cobra.Command{
		Use: use, Short: short, Args: cobra.NoArgs,
		RunE: func(command *cobra.Command, _ []string) error {
			run, err := directActionRun(effect)
			if err != nil {
				return err
			}

			output := filepath.Join(workDir, "envelope.json")

			return runDirectAction(command.Context(), dependencies, run, effect, id, output, githubOutputPath(command, githubOutput))
		},
	}
	flags := command.Flags()
	flags.StringVar(&workDir, "work-dir", ".", "Directory for the terminal envelope")
	flags.StringVar(&githubOutput, "github-output", "", "Actions output file (defaults to GITHUB_OUTPUT)")

	if effect {
		flags.StringVar(&id, "operation-id", "", "Committed effect operation ID")
		requireFlags(command, "operation-id")
	}

	return command
}

func directActionRun(effect bool) (operation.Run, error) {
	const (
		controller = "clwsgruk/snapforge/.github/workflows/"
		ref        = "@refs/heads/gha"
	)

	event := os.Getenv("GITHUB_EVENT_NAME")
	switch os.Getenv("GITHUB_WORKFLOW_REF") {
	case controller + action.OperatorWorkflow + ref:
		if event == "workflow_dispatch" && os.Getenv("GITHUB_ACTOR") == operation.OperatorBot &&
			os.Getenv("GITHUB_TRIGGERING_ACTOR") == operation.OperatorBot {
			return automaticRun(action.OperatorWorkflow)
		}
	case controller + operation.MonitorWorkflow + ref:
		if effect && (event == "workflow_dispatch" || event == "schedule") {
			return automaticRun(operation.MonitorWorkflow)
		}
	}

	return operation.Run{}, errDirectActionRun
}

func runDirectAction(ctx context.Context, dependencies workerDependencies, run operation.Run, effect bool,
	id, output, githubOutput string,
) error {
	client, err := dependencies.client()
	if err != nil {
		return err
	}

	refresh := func(ctx context.Context) (snapshot.Dashboard, error) {
		return action.ReadTrustedDashboard(ctx, client, run.Repository, "refs/heads/data")
	}

	dashboard, err := refresh(ctx)
	if err != nil {
		return err
	}

	now := nonNilNow(dependencies.now)

	if !effect {
		input := action.DecisionInput{
			RequestID: os.Getenv("SNAPFORGE_REQUEST_ID"), Action: operation.Action(os.Getenv("SNAPFORGE_ACTION")),
			SubjectID: os.Getenv("SNAPFORGE_SUBJECT_ID"), ExpectedBinding: os.Getenv("SNAPFORGE_EXPECTED_BINDING"),
			Actor: os.Getenv("SNAPFORGE_ACTOR"), Guidance: os.Getenv("SNAPFORGE_GUIDANCE"),
		}

		event, err := action.EvaluateDispatch(dashboard, input, run, now())
		if err != nil {
			return err
		}

		return action.WriteClaimResult(event, output, githubOutput)
	}

	target, err := actionTarget(dependencies)
	if err != nil {
		return err
	}

	event, err := action.ExecuteClaim(ctx, dashboard, id, run, target, refresh, now)
	if err != nil {
		return err
	}

	return action.WriteClaimResult(event, output, githubOutput)
}
