package main

import (
	"context"
	"errors"
	"os"
	"path/filepath"

	"github.com/clwsgruk/snapforge/internal/action"
	"github.com/clwsgruk/snapforge/internal/databranch"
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
	command.AddCommand(newDirectActionCommand(dependencies, false), newDirectActionCommand(dependencies, true))

	return command
}

func resolveActionRun(workflow string) (operation.Run, error) {
	run, err := workerprocess.ResolveRun(operation.Run{Workflow: workflow}, workerprocess.RunOverrides{})
	if err != nil || run.Repository != "clwsgruk/snapforge" {
		return operation.Run{}, errActionRun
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
			return resolveActionRun(action.OperatorWorkflow)
		}
	case controller + operation.MonitorWorkflow + ref:
		if effect && (event == "workflow_dispatch" || event == "schedule") {
			return resolveActionRun(operation.MonitorWorkflow)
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

	refresh := func(ctx context.Context) (databranch.Dashboard, error) {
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
