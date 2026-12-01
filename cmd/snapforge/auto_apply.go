package main

import (
	"errors"
	"fmt"
	"os"
	"path/filepath"
	"slices"

	"github.com/clwsgruk/snapforge/internal/action"
	"github.com/clwsgruk/snapforge/internal/observation"
	"github.com/clwsgruk/snapforge/internal/operation"
	"github.com/clwsgruk/snapforge/internal/snapshot"
	"github.com/clwsgruk/snapforge/internal/workerprocess"
	"github.com/spf13/cobra"
)

var errAutomaticRun = errors.New("automatic effects require a valid controller Actions run")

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

	dashboard, err := loadOperatorDashboard(cmd.Context(), client, operatorCommandOptions{
		controller: run.Repository, stateRef: "refs/heads/data",
	})
	if err != nil {
		return err
	}

	scan := run

	if classificationID != "" {
		var ok bool

		scan, dashboard, ok = classificationEffectRoute(dashboard, classificationID, run)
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

// classificationEffectRoute scopes the existing automatic effect router to the
// exact transient verdict of this authenticated and published classifier run.
func classificationEffectRoute(dashboard snapshot.Dashboard, id string, run operation.Run) (operation.Run, snapshot.Dashboard, bool) {
	scan := dashboard.LastScan
	if scan == nil || scan.Run.Repository != run.Repository || scan.Run.Workflow != "monitor.yml" {
		return operation.Run{}, snapshot.Dashboard{}, false
	}

	for _, op := range dashboard.Operations {
		if op.ID != id || op.Kind != operation.KindClassify || op.Status != operation.StatusSucceeded || op.ClassificationResult == nil ||
			op.ClassificationResult.Disposition != observation.Transient || !slices.ContainsFunc(op.Phases, func(phase snapshot.Phase) bool {
			return phase.Run == run && phase.Status == snapshot.PhaseSuccess
		}) {
			continue
		}

		source := op.ClassificationResult.Source
		repo := op.Subject.Repository

		latest := snapshot.LatestClassification(dashboard.Classifications, repo, op.Subject.FindingID)
		if latest == nil || !latest.Authoritative || latest.Disposition != observation.Transient ||
			latest.ID != operation.AssessmentID(source.FindingID, source.ObservationRef, source.PolicyRevision, operation.ClassifierAgentID) {
			return operation.Run{}, snapshot.Dashboard{}, false
		}

		for _, finding := range dashboard.Findings {
			if finding.Repository != repo || !source.MatchesFinding(finding) ||
				!snapshot.HasCurrentRepairCoverage(scan, dashboard.Coverage, finding) {
				continue
			}

			effectID, _ := operation.AutomaticEffectIDs(repo, finding.ID)
			filtered := dashboard

			filtered.Operations = nil
			for _, effect := range dashboard.Operations {
				if effect.ID == effectID {
					filtered.Operations = append(filtered.Operations, effect)
				}
			}

			return scan.Run, filtered, true
		}
	}

	return operation.Run{}, snapshot.Dashboard{}, false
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

			if !legacy {
				if !cmd.Flags().Changed("output") {
					output = filepath.Join(workDir, "envelope.json")
				}

				githubOutput = githubOutputPath(cmd, githubOutput)
			}

			if admit {
				event, mode, err := action.PlanAutomatic(dashboard, binding, run, dependencies.now())
				if err != nil {
					return err
				}

				return writeAutomaticOutput(event, mode, output, githubOutput)
			}

			var target action.GitHub

			if token := os.Getenv("SNAPFORGE_TARGET_PAT"); token != "" {
				targetClient, err := dependencies.clientWithToken(token)
				if err != nil {
					return err
				}

				var ok bool

				target, ok = targetClient.(action.GitHub)
				if !ok {
					return errTargetCapability
				}
			}

			event, err := action.ExecuteAutomatic(cmd.Context(), dashboard, binding, run, dependencies.now(), target, reconcileOnly)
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

	if legacy {
		command.Flags().BoolVar(&reconcileOnly, "reconcile-only", false, "Read existing effect evidence without issuing a target write")
		command.Flags().BoolVar(&admit, "admit", false, "Plan an admission without using a target credential")
	} else {
		command.Flags().StringVar(&workDir, "work-dir", ".", "Directory for the admission or outcome envelope")
	}

	requireFlags(command, "operation-id", "run-name")

	return command
}

func automaticRun(workflow string) (operation.Run, error) {
	run, err := workerprocess.ResolveRun(operation.Run{Workflow: workflow}, workerprocess.RunOverrides{})
	if err != nil || run.Repository != "clwsgruk/snapforge" {
		return operation.Run{}, errAutomaticRun
	}

	return run, nil
}

func writeAutomaticOutput(event operation.Envelope, mode, filename, outputPath string) error {
	if event.EventID != "" {
		encoded, err := encodeOperatorEnvelope(event)
		if err != nil {
			return err
		}

		if err := workerprocess.WriteFile(filename, encoded); err != nil {
			return err
		}
	}

	return workerprocess.AppendGitHubOutputs(outputPath, map[string]string{"event-id": event.EventID, "mode": mode})
}
