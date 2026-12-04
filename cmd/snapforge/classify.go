package main

import (
	"context"
	"fmt"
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

type classificationRunner struct {
	workspaceRoot, outputRoot string
	evidence                  *agent.EvidenceRecorder
}

func newClassifyCommand(dependencies workerDependencies) *cobra.Command {
	command := newCommandGroup("classify", "Classify a verified failed attempt with a read-only agent")
	command.AddCommand(newClaimedClassificationCommand(dependencies))

	return command
}

func (o classificationRunner) newClassifier() (triage.Classifier, error) {
	profile, err := agent.NewOpenCodeProfile(os.Getenv("AGENT_IMAGE"), o.outputRoot, classificationTimeout)
	if err != nil {
		return nil, err
	}

	return triage.AgentClassifier{
		Runner: agent.Docker{Evidence: o.evidence}, Profile: profile, WorkspaceRoot: o.workspaceRoot, OutputRoot: o.outputRoot,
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
				audit := &agent.EvidenceRecorder{Directory: filepath.Join(directory, "public", "public")}
				runner := classificationRunner{evidence: audit, workspaceRoot: filepath.Join(directory, "work"), outputRoot: filepath.Join(directory, "private")}

				outcome, err := setup.outcome()
				if err != nil {
					return err
				}

				var (
					verdict *operation.ClassificationResult
					stage   string
				)

				switch outcome {
				case "":
					verdict, outcome, stage = scan.New(client).ClassifyReserved(ctx, state, id, claim.Subject, runner.newClassifier)
				case operation.OutcomeWorkerError:
					stage = "agent-setup"
				}

				if stage != "" {
					// The stage is a fixed public label. Publication depends on the envelope.
					_, _ = fmt.Fprintf(cmd.ErrOrStderr(), "Classification worker failed at stage %s\n", stage)
				}

				job.PublicEvidence = audit.Files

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
