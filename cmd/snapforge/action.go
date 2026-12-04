package main

import (
	"context"
	"errors"
	"os"
	"path/filepath"

	"github.com/clwsgruk/snapforge/internal/action"
	"github.com/clwsgruk/snapforge/internal/databranch"
	"github.com/clwsgruk/snapforge/internal/github"
	"github.com/clwsgruk/snapforge/internal/operation"
	"github.com/clwsgruk/snapforge/internal/workerprocess"
	"github.com/spf13/cobra"
)

var (
	errTargetCapability = errors.New("target GitHub client does not support guarded effects")
	errActionRun        = errors.New("actions require a valid controller Actions run")
	errDirectActionRun  = errors.New("untrusted producer workflow, event, or triggering actor for action")
)

func newActionCommand(dependencies workerDependencies) *cobra.Command {
	command := newCommandGroup("action", "Decide or apply a bound dashboard action")
	command.AddCommand(
		newDirectActionCommand(dependencies, "evaluate", "Evaluate the authenticated operator dispatch"),
		newDirectActionCommand(dependencies, "credential-scope", "Report the credential scope of an owned target effect"),
		newDirectActionCommand(dependencies, "execute", "Perform or reconcile one committed target effect"),
	)

	return command
}

func resolveActionRun(workflow string) (operation.Run, error) {
	run, err := workerprocess.ResolveRun(operation.Run{Workflow: workflow}, workerprocess.RunOverrides{})
	if err != nil || run.Repository != "clwsgruk/snapforge" {
		return operation.Run{}, errActionRun
	}

	return run, nil
}

func newDirectActionCommand(dependencies workerDependencies, use, short string) *cobra.Command {
	var id, workDir, githubOutput string

	command := &cobra.Command{
		Use: use, Short: short, Args: cobra.NoArgs,
		RunE: func(command *cobra.Command, _ []string) error {
			run, err := directActionRun(use != "evaluate")
			if err != nil {
				return err
			}

			output := filepath.Join(workDir, "envelope.json")

			return runDirectAction(command.Context(), dependencies, run, use, id, output, githubOutputPath(command, githubOutput))
		},
	}

	flags := command.Flags()
	if use != "credential-scope" {
		flags.StringVar(&workDir, "work-dir", ".", "Directory for the terminal envelope")
	}

	flags.StringVar(&githubOutput, "github-output", "", "Actions output file (defaults to GITHUB_OUTPUT)")

	if use != "evaluate" {
		flags.StringVar(&id, "operation-id", "", "Committed effect operation ID")
		requireFlags(command, "operation-id")
	}

	return command
}

func directActionRun(effect bool) (operation.Run, error) {
	const (
		controller = "clwsgruk/snapforge/.github/workflows/"
		ref        = "@" + operation.ControllerRef
	)

	event := os.Getenv("GITHUB_EVENT_NAME")
	switch os.Getenv("GITHUB_WORKFLOW_REF") {
	case controller + action.OperatorWorkflow + ref:
		if event == "workflow_dispatch" && os.Getenv("GITHUB_ACTOR") == operation.OperatorBot &&
			os.Getenv("GITHUB_TRIGGERING_ACTOR") == operation.OperatorBot {
			return resolveActionRun(action.OperatorWorkflow)
		}
	case controller + operation.MonitorWorkflow + ref:
		if effect && (event == "workflow_dispatch" || event == "schedule") {
			return resolveActionRun(operation.MonitorWorkflow)
		}
	}

	return operation.Run{}, errDirectActionRun
}

func runDirectAction(ctx context.Context, dependencies workerDependencies, run operation.Run, use string,
	id, output, githubOutput string,
) error {
	client, err := dependencies.client()
	if err != nil {
		return err
	}

	refresh := func(ctx context.Context) (databranch.Dashboard, error) {
		return action.ReadTrustedDashboard(ctx, client, run.Repository, "refs/heads/data")
	}

	dashboard, err := refresh(ctx)
	if err != nil {
		return err
	}

	now := nonNilNow(dependencies.now)

	if use == "evaluate" {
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

	scope, err := action.ClaimCredentialScope(dashboard, id, run, now())
	if err != nil {
		return err
	}

	if use == "credential-scope" {
		return workerprocess.AppendGitHubOutputs(githubOutput, map[string]string{"scope": string(scope)})
	}

	target, err := actionTarget(dependencies, scope)
	if err != nil {
		return err
	}

	event, err := action.ExecuteClaim(ctx, dashboard, id, run, target, refresh, now)
	if err != nil {
		return err
	}

	return action.WriteClaimResult(event, output, githubOutput)
}

func actionTarget(dependencies workerDependencies, scope action.CredentialScope) (action.ClaimTarget, error) {
	var (
		result action.ClaimTarget
		token  string
	)

	switch scope {
	case action.WorkflowCredential:
		token = os.Getenv("SNAPFORGE_WORKFLOW_PAT")
	case action.ContributionCredential:
		token = os.Getenv("SNAPFORGE_CONTRIBUTION_PAT")
	default:
		return result, errTargetCapability
	}

	if token == "" {
		return result, nil
	}

	targetClient, err := dependencies.clientWithToken(token)
	if err != nil {
		return result, err
	}

	target, ok := targetClient.(action.GitHub)
	if !ok {
		return result, errTargetCapability
	}

	result.GitHub = target
	if scope == action.ContributionCredential {
		result.PullRequestCLI = github.RepositoryCLI{AuthToken: token}
	}

	return result, nil
}
