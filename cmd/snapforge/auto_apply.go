package main

import (
	"errors"
	"fmt"
	"os"
	"strconv"

	"github.com/clwsgruk/snapforge/internal/features/apply"
	"github.com/clwsgruk/snapforge/internal/operation"
	"github.com/spf13/cobra"
)

var errAutomaticRun = errors.New("automatic effects require a valid controller Actions run")

func newRouteAutomaticEffectsCommand(dependencies workerDependencies) *cobra.Command {
	return &cobra.Command{
		Use: "route-auto-effects", Short: "Dispatch covered automatic rerun and FYI reservations", Args: cobra.NoArgs,
		RunE: func(cmd *cobra.Command, _ []string) error {
			run, err := automaticRun("monitor.yml")
			if err != nil {
				return err
			}

			client, err := dependencies.client()
			if err != nil {
				return err
			}

			router, ok := client.(apply.AutomaticDispatcher)
			if !ok {
				return errTargetCapability
			}

			dashboard, err := loadOperatorDashboard(cmd.Context(), client, operatorCommandOptions{
				controller: run.Repository, stateRef: "refs/heads/data",
			})
			if err != nil {
				return err
			}

			count, err := apply.RouteAutomatic(cmd.Context(), router, dashboard, run, dependencies.now())
			if err != nil {
				return err
			}

			_, err = fmt.Fprintf(cmd.OutOrStdout(), "Dispatched %d automatic effect(s)\n", count)

			return err
		},
	}
}

func newAutomaticApplyCommand(dependencies workerDependencies) *cobra.Command {
	var (
		operationID, title, output, githubOutput string
		admit, reconcileOnly                     bool
	)

	command := &cobra.Command{
		Use: "auto-apply", Short: "Admit or perform one bound automatic effect", Args: cobra.NoArgs,
		RunE: func(cmd *cobra.Command, _ []string) error {
			binding, err := operation.ParseAutomaticEffectRunName(title)
			if err != nil {
				return err
			}

			if binding.OperationID != operationID {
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

			dashboard, err := loadOperatorDashboard(cmd.Context(), client, operatorCommandOptions{
				controller: run.Repository, stateRef: "refs/heads/data",
			})
			if err != nil {
				return err
			}

			if admit {
				event, mode, err := apply.PlanAutomatic(dashboard, binding, run, dependencies.now())
				if err != nil {
					return err
				}

				return writeAutomaticOutput(event, mode, output, githubOutput)
			}

			var target apply.GitHub

			if token := os.Getenv("SNAPFORGE_TARGET_PAT"); token != "" {
				targetClient, err := dependencies.clientWithToken(token)
				if err != nil {
					return err
				}

				var ok bool

				target, ok = targetClient.(apply.GitHub)
				if !ok {
					return errTargetCapability
				}
			}

			event, err := apply.ExecuteAutomatic(cmd.Context(), dashboard, binding, run, dependencies.now(), target, reconcileOnly)
			if err != nil {
				return err
			}

			return writeAutomaticOutput(event, "", output, githubOutput)
		},
	}
	command.Flags().StringVar(&operationID, "operation-id", "", "Reserved automatic operation ID")
	command.Flags().StringVar(&title, "run-name", "", "Exact workflow dispatch binding")
	command.Flags().StringVar(&output, "output", "envelope.json", "Admission or outcome envelope file")
	command.Flags().StringVar(&githubOutput, "github-output", "", "Actions outputs file")
	command.Flags().BoolVar(&reconcileOnly, "reconcile-only", false, "Read existing effect evidence without issuing a target write")
	command.Flags().BoolVar(&admit, "admit", false, "Plan an admission without using a target credential")
	requireFlags(command, "operation-id", "run-name")

	return command
}

func automaticRun(workflow string) (operation.Run, error) {
	repository := os.Getenv("GITHUB_REPOSITORY")
	id, errID := strconv.ParseInt(os.Getenv("GITHUB_RUN_ID"), 10, 64)
	attempt, errAttempt := strconv.Atoi(os.Getenv("GITHUB_RUN_ATTEMPT"))

	if repository != "clwsgruk/snapforge" || errID != nil || errAttempt != nil || id <= 0 || attempt <= 0 {
		return operation.Run{}, errAutomaticRun
	}

	return operation.Run{Repository: repository, Workflow: workflow, ID: id, Attempt: attempt}, nil
}

func writeAutomaticOutput(event operation.Envelope, mode, filename, outputPath string) error {
	if event.EventID != "" {
		encoded, err := encodeOperatorEnvelope(event)
		if err != nil {
			return err
		}

		if err := writeWorkerFile(filename, encoded); err != nil {
			return err
		}
	}

	return appendGitHubOutputs(outputPath, map[string]string{"event-id": event.EventID, "mode": mode})
}
