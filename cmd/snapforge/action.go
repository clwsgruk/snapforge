package main

import (
	"context"
	"errors"
	"fmt"
	"os"
	"path/filepath"
	"time"

	"github.com/clwsgruk/snapforge/internal/action"
	"github.com/clwsgruk/snapforge/internal/operation"
	"github.com/clwsgruk/snapforge/internal/snapshot"
	"github.com/clwsgruk/snapforge/internal/workerprocess"
	"github.com/spf13/cobra"
)

var (
	errTargetCapability = errors.New("target GitHub client does not support guarded effects")
	errAutomaticRun     = errors.New("automatic effects require a valid controller Actions run")
)

func newActionCommand(dependencies workerDependencies) *cobra.Command {
	command := newCommandGroup("action", "Decide or apply a bound dashboard action")
	command.Long = `Decide or apply a bound dashboard action.

The decide, apply, normalize-decision and normalize-apply phases require --request.
By default the workers write envelope-raw.json under --work-dir. The normalizers
read that raw envelope and write envelope.json under --work-dir. Their
--github-output flag defaults to the GITHUB_OUTPUT environment variable.`
	command.AddCommand(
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

func newRouteAutomaticEffectsCommand(dependencies workerDependencies) *cobra.Command {
	var classificationID string

	command := &cobra.Command{
		Use: "route-auto-effects", Short: "Dispatch covered automatic rerun and FYI reservations", Args: cobra.NoArgs,
		RunE: func(cmd *cobra.Command, _ []string) error {
			return runRouteAutomaticEffects(cmd, dependencies, classificationID)
		},
	}

	command.Flags().StringVar(&classificationID, "classification-operation-id", "", "Route the ordinary rerun of this published classifier result")

	return command
}

func runRouteAutomaticEffects(cmd *cobra.Command, dependencies workerDependencies, classificationID string) error {
	workflow := "monitor.yml"
	if classificationID != "" {
		workflow = operation.ClassificationWorkflow
	}

	run, err := automaticRun(workflow)
	if err != nil {
		return err
	}

	client, err := dependencies.client()
	if err != nil {
		return err
	}

	router, ok := client.(action.AutomaticDispatcher)
	if !ok {
		return errTargetCapability
	}

	dashboard, err := action.ReadTrustedDashboard(cmd.Context(), client, run.Repository, "refs/heads/data")
	if err != nil {
		return err
	}

	scan := run

	if classificationID != "" {
		var ok bool

		scan, dashboard, ok = action.ClassificationEffectRoute(dashboard, classificationID, run)
		if !ok {
			return nil
		}
	}

	count, err := action.RouteAutomatic(cmd.Context(), router, dashboard, scan, dependencies.now())
	if err != nil {
		return err
	}

	_, err = fmt.Fprintf(cmd.OutOrStdout(), "Dispatched %d automatic effect(s)\n", count)

	return err
}
