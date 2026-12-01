package main

import (
	"context"
	"encoding/json"
	"errors"
	"fmt"
	"os"
	"time"

	"github.com/clwsgruk/snapforge/internal/agent"
	"github.com/clwsgruk/snapforge/internal/observation"
	"github.com/clwsgruk/snapforge/internal/operation"
	"github.com/clwsgruk/snapforge/internal/scan"
	"github.com/clwsgruk/snapforge/internal/snapshot"
	"github.com/clwsgruk/snapforge/internal/triage"
	"github.com/clwsgruk/snapforge/internal/workerprocess"
	"github.com/spf13/cobra"
)

const classificationTimeout = 8 * time.Minute

var errClassificationDispatch = errors.New("invalid classification workflow dispatch")

type classificationDispatch struct {
	OperationID string
	Subject     operation.Subject
	Run         operation.Run
}

func newClassifyCommand(dependencies workerDependencies) *cobra.Command {
	var (
		dispatch                               classificationDispatch
		legacyController, legacyRepository     string
		workspaceRoot, outputRoot, output      string
		runnerUnavailable, providerUnavailable bool
	)

	cmd := &cobra.Command{
		Use: "classify", Short: "Classify a verified failed attempt with a read-only agent", Args: cobra.NoArgs,
		RunE: func(cmd *cobra.Command, _ []string) error {
			dispatch := dispatch

			flags := cmd.Flags()
			if flags.Changed("repository") {
				dispatch.Subject.Repository = legacyRepository
			}

			if flags.Changed("controller") {
				dispatch.Run.Repository = legacyController
			}

			dispatch.Run.Workflow = operation.ClassificationWorkflow

			run, err := workerprocess.ResolveRun(dispatch.Run, workerprocess.RunOverrides{
				Repository: flags.Changed("run-repository") || flags.Changed("controller"),
				ID:         flags.Changed("run-id"),
				Attempt:    flags.Changed("run-attempt"),
			})
			if err != nil {
				return err
			}

			dispatch.Run = run

			if !operation.ValidIdentifier(dispatch.OperationID) || !operation.ValidRepository(dispatch.Subject.Repository) ||
				!operation.ValidIdentifier(dispatch.Subject.FindingID) {
				return errClassificationDispatch
			}

			var classification *operation.ClassificationResult

			outcome := operation.OutcomeWorkerError

			switch {
			case providerUnavailable:
				outcome = operation.OutcomeProviderUnavailable
			case !runnerUnavailable:
				ctx, cancel := context.WithTimeout(cmd.Context(), classificationTimeout)
				defer cancel()

				classification, outcome = classifyReserved(ctx, dispatch, workspaceRoot, outputRoot)
			}

			event := operation.Envelope{
				SchemaVersion: operation.SchemaVersion, Kind: operation.KindClassify, OperationID: dispatch.OperationID,
				EventID: fmt.Sprintf("evt-classify-%d-%d", dispatch.Run.ID, dispatch.Run.Attempt),
				Run:     &dispatch.Run, OccurredAt: dependencies.now().UTC(), Subject: dispatch.Subject,
				Status: outcome.Status(), Outcome: outcome, Reason: operation.ClassificationReason(outcome),
				Classification: classification,
			}
			if err := event.Validate(); err != nil {
				return errClassificationDispatch
			}

			data, err := json.Marshal(event)
			if err != nil {
				return err
			}

			return workerprocess.WriteFile(output, data)
		},
	}
	cmd.Flags().StringVar(&dispatch.OperationID, "operation-id", "", "Published classification operation ID")
	cmd.Flags().StringVar(&dispatch.Subject.Repository, "target-repository", "", "Target repository")
	cmd.Flags().StringVar(&dispatch.Subject.FindingID, "finding-id", "", "Reserved finding ID")
	cmd.Flags().StringVar(&dispatch.Run.Repository, "run-repository", "", "Actions run repository (defaults to GITHUB_REPOSITORY)")
	cmd.Flags().Int64Var(&dispatch.Run.ID, "run-id", 0, "Actions run ID (defaults to GITHUB_RUN_ID)")
	cmd.Flags().IntVar(&dispatch.Run.Attempt, "run-attempt", 0, "Actions run attempt (defaults to GITHUB_RUN_ATTEMPT)")
	cmd.Flags().StringVar(&workspaceRoot, "workspace-root", "", "Private checkout root")
	cmd.Flags().StringVar(&outputRoot, "private-output-root", "", "Private agent output root")
	cmd.Flags().StringVar(&output, "output", "", "Public envelope path")
	cmd.Flags().BoolVar(&runnerUnavailable, "runner-unavailable", false, "Account for sandbox setup failure without invoking the agent")
	cmd.Flags().BoolVar(&providerUnavailable, "provider-unavailable", false, "Account for missing provider access without invoking the agent")
	cmd.Flags().StringVar(&legacyController, "controller", "", "Legacy controller repository flag")
	cmd.Flags().StringVar(&legacyRepository, "repository", "", "Legacy target repository flag")

	for _, name := range []string{"controller", "repository"} {
		if err := cmd.Flags().MarkHidden(name); err != nil {
			panic(err)
		}
	}

	cmd.MarkFlagsMutuallyExclusive("controller", "run-repository")
	cmd.MarkFlagsMutuallyExclusive("repository", "target-repository")
	cmd.MarkFlagsOneRequired("repository", "target-repository")
	requireFlags(cmd, "operation-id", "finding-id", "workspace-root", "private-output-root", "output")

	return cmd
}

func classifyReserved(ctx context.Context, dispatch classificationDispatch, workspaceRoot, outputRoot string) (*operation.ClassificationResult, operation.Outcome) {
	client, dashboard, err := classificationDashboard(ctx, dispatch.Run.Repository)
	if err != nil {
		return nil, operation.OutcomeWorkerError
	}

	reservation, found := classificationReservation(dashboard, dispatch)
	if !found {
		return nil, operation.OutcomeStaleBinding
	}

	finding, current := snapshot.CurrentClassificationSource(dashboard, reservation)
	if !current {
		return nil, operation.OutcomeStaleBinding
	}

	source := *reservation.ClassificationSource
	collector := scan.New(client)

	input, err := collector.ClassificationEvidence(ctx, finding, source)
	if errors.Is(err, scan.ErrClassificationSourceChanged) {
		return nil, operation.OutcomeStaleBinding
	}

	if err != nil {
		return nil, operation.OutcomeWorkerError
	}

	profile, err := agent.NewOpenCodeProfile(agent.OpenCodeOptions{
		Image: os.Getenv("AGENT_IMAGE"), ProviderURL: "http://10.89.250.3:8081/api/v1",
		Network: "snapforge-repair", ProxyURL: "http://10.89.250.2:3128", Timeout: classificationTimeout,
	})
	if err != nil {
		return nil, operation.OutcomeWorkerError
	}

	classifier := triage.AgentClassifier{
		Runner: agent.Podman{}, Profile: profile, WorkspaceRoot: workspaceRoot, OutputRoot: outputRoot,
		PrepareWorkspace: prepareClassificationCheckout,
	}

	verdict, outcome := classifyEvidence(ctx, source, input, classifier)
	if verdict == nil {
		return nil, outcome
	}

	err = collector.VerifyClassificationRun(ctx, finding, source)
	if errors.Is(err, scan.ErrClassificationSourceChanged) {
		return nil, operation.OutcomeStaleBinding
	}

	if err != nil {
		return nil, operation.OutcomeWorkerError
	}

	return verdict, outcome
}

func classificationReservation(dashboard snapshot.Dashboard, dispatch classificationDispatch) (snapshot.Operation, bool) {
	for _, item := range dashboard.Operations {
		if item.ID == dispatch.OperationID && item.Subject == dispatch.Subject &&
			item.Kind == operation.KindClassify && item.Status == operation.StatusPending && len(item.Phases) == 0 {
			return item, true
		}
	}

	return snapshot.Operation{}, false
}

func classifyEvidence(ctx context.Context, source operation.ClassificationSource, input triage.AssessmentInput, classifier triage.Classifier) (*operation.ClassificationResult, operation.Outcome) {
	baseline, err := triage.New(triage.Registry(), nil).Assess(ctx, input)
	if err != nil {
		return nil, operation.OutcomeWorkerError
	}

	if !baseline.AgentRequired || baseline.PolicyRevision != source.PolicyRevision ||
		!source.MatchesAssessment(input.Finding.Repository, baseline.Classification) {
		return nil, operation.OutcomeStaleBinding
	}

	assessment, err := triage.New(triage.Registry(), classifier).Assess(ctx, input)
	switch {
	case errors.Is(err, triage.ErrProviderRefusal):
		return nil, operation.OutcomeProviderRefusal
	case errors.Is(err, triage.ErrProviderUnavailable):
		return nil, operation.OutcomeProviderUnavailable
	case err != nil:
		return nil, operation.OutcomeWorkerError
	}

	result := operation.ClassificationResult{
		Source: source, Confidence: assessment.Classification.Confidence, Disposition: observation.Unknown,
	}
	if assessment.Classification.Authoritative && !assessment.ReviewRequired {
		result.Disposition = assessment.Classification.Disposition
	}

	if result.Validate() != nil {
		return nil, operation.OutcomeWorkerError
	}

	return &result, operation.OutcomeCompleted
}

func prepareClassificationCheckout(ctx context.Context, repository, sha, dir string) error {
	url, err := agent.RepositoryURL(repository)
	if err != nil {
		return err
	}

	if err := os.MkdirAll(dir, 0o700); err != nil {
		return err
	}

	if _, err := runRepairGit(ctx, dir, "init"); err != nil {
		return err
	}

	if _, err := runRepairGit(ctx, dir, "remote", "add", "origin", url); err != nil {
		return err
	}

	if _, err := runRepairGit(ctx, dir, "fetch", "--no-tags", "--depth=1", "origin", sha); err != nil {
		return err
	}

	if _, err := runRepairGit(ctx, dir, "checkout", "--detach", sha); err != nil {
		return err
	}

	return agent.ValidateRepository(ctx, dir, repository)
}
