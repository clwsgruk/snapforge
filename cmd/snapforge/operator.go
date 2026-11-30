package main

import (
	"context"
	"encoding/json"
	"errors"
	"fmt"
	"time"

	"github.com/clwsgruk/snapforge/internal/features/dashboard/branch"
	"github.com/clwsgruk/snapforge/internal/features/decision"
	"github.com/clwsgruk/snapforge/internal/operation"
	"github.com/clwsgruk/snapforge/internal/snapshot"
	"github.com/spf13/cobra"
)

var (
	errUntrustedOperatorSnapshot = errors.New("operator decision snapshot is not trusted and current")
	errDecisionNotPublished      = errors.New("decision outcome was not published before the apply admission deadline")
)

type operatorCommandOptions struct {
	operationID     string
	requestID       string
	action          string
	subjectID       string
	actionID        string
	expectedBinding string
	guidance        string
	actor           string
	repository      string
	findingID       string
	proposalID      string
	parentID        string
	retryOf         string
	controller      string
	stateRef        string
	runRepository   string
	workflow        string
	runID           int64
	runAttempt      int
	jobID           int64
	outputPath      string
	inputPath       string
	githubOutput    string
	stepOutcome     string
	normalize       bool
}

func (o *operatorCommandOptions) flags(command *cobra.Command, kind operation.Kind) {
	command.Flags().StringVar(&o.operationID, "operation-id", "", "Deterministic request operation identity")
	command.Flags().StringVar(&o.requestID, "request-id", "", "Stable operator request identity")
	command.Flags().StringVar(&o.action, "action", "", "Allowlisted operator action")
	command.Flags().StringVar(&o.subjectID, "subject-id", "", "Pending action or operation identity")
	command.Flags().StringVar(&o.actionID, "action-id", "", "Bound pending action identity")
	command.Flags().StringVar(&o.expectedBinding, "expected-binding", "", "Expected pending-action binding hash")
	command.Flags().StringVar(&o.guidance, "guidance", "", "Redacted operator revision guidance")
	command.Flags().StringVar(&o.actor, "actor", operation.OperatorActor, "Server-verified human operator")
	command.Flags().StringVar(&o.repository, "repository", "", "Target repository")
	command.Flags().StringVar(&o.findingID, "finding-id", "", "Bound finding identity")
	command.Flags().StringVar(&o.proposalID, "proposal-id", "", "Bound proposal identity")
	command.Flags().StringVar(&o.parentID, "parent-operation-id", "", "Parent operation identity")
	command.Flags().StringVar(&o.retryOf, "retry-of", "", "Retried operation identity")
	command.Flags().StringVar(&o.controller, "controller-repository", "clwsgruk/snapforge", "Controller repository containing the data branch")
	command.Flags().StringVar(&o.stateRef, "state-ref", "refs/heads/data", "Publisher-owned data ref")
	command.Flags().StringVar(&o.runRepository, "run-repository", "clwsgruk/snapforge", "Controller Actions run repository")
	command.Flags().StringVar(&o.workflow, "workflow", string(kind)+".yml", "Producer workflow file name")
	command.Flags().Int64Var(&o.runID, "run-id", 0, "Controller workflow run ID")
	command.Flags().IntVar(&o.runAttempt, "run-attempt", 1, "Controller workflow run attempt")
	command.Flags().Int64Var(&o.jobID, "job-id", 0, "Controller Actions job ID, when known")
	command.Flags().StringVar(&o.outputPath, "output", "envelope.json", "Normalized operation envelope output")
	command.Flags().StringVar(&o.inputPath, "input", "envelope-raw.json", "Unnormalized worker envelope input")
	command.Flags().StringVar(&o.githubOutput, "github-output", "", "GitHub step output file")
	command.Flags().StringVar(&o.stepOutcome, "step-outcome", "", "Observed Actions worker step outcome")
	command.Flags().BoolVar(&o.normalize, "normalize", false, "Normalize a prior worker result without GitHub access")
	requireFlags(command, "operation-id", "request-id", "action", "subject-id", "repository", "run-id")
}

func (o operatorCommandOptions) run() operation.Run {
	return operation.Run{Repository: o.runRepository, Workflow: o.workflow, ID: o.runID, Attempt: o.runAttempt, JobID: o.jobID}
}

func (o operatorCommandOptions) subject() operation.Subject {
	return operation.Subject{Repository: o.repository, FindingID: o.findingID, ProposalID: o.proposalID, ActionID: o.actionID}
}

func (o operatorCommandOptions) lineage() operation.Lineage {
	return operation.Lineage{ParentOperationID: o.parentID, RetryOf: o.retryOf}
}

func (o operatorCommandOptions) decisionRequest(now func() time.Time) decision.Request {
	return decision.Request{
		OperationID: o.operationID, RequestID: o.requestID, Action: operation.Action(o.action), SubjectID: o.subjectID,
		ExpectedBinding: o.expectedBinding, Guidance: o.guidance, Actor: o.actor,
		Subject: o.subject(), Lineage: o.lineage(), Run: o.run(), OccurredAt: now().UTC(),
	}
}

func (o operatorCommandOptions) expected(kind operation.Kind, now func() time.Time) operation.Expected {
	return operation.Expected{
		OperationID: o.operationID, Kind: kind, Run: o.run(), Subject: o.subject(), Lineage: o.lineage(),
		RequestID: o.requestID, StepOutcome: operation.StepOutcome(o.stepOutcome), OccurredAt: now().UTC(),
	}
}

func loadOperatorDashboard(ctx context.Context, client workerGitHub, options operatorCommandOptions) (snapshot.Dashboard, error) {
	source := branch.NewSource(branch.ClientProviderFunc(func(context.Context) (branch.Client, error) {
		return client, nil
	}), branch.SourceOptions{Repository: options.controller, StateRef: options.stateRef, SnapshotPath: "dashboard.json"})

	view, err := source.Current(ctx)
	if err != nil {
		return snapshot.Dashboard{}, fmt.Errorf("read operator decision snapshot: %w", err)
	}

	if !view.Trusted || view.Stale {
		return snapshot.Dashboard{}, errUntrustedOperatorSnapshot
	}

	operations := make([]snapshot.Operation, 0, len(view.Operations))
	for _, op := range view.Operations {
		operations = append(operations, op.Operation)
	}

	return snapshot.Dashboard{Operations: operations, PendingActions: view.PendingActions, AllowedControls: view.AllowedControls}, nil
}

func waitForDecision(ctx context.Context, client workerGitHub, options operatorCommandOptions) (snapshot.Dashboard, error) {
	deadline := time.NewTimer(10 * time.Minute)
	defer deadline.Stop()

	var lastErr error

	for {
		dashboard, err := loadOperatorDashboard(ctx, client, options)
		if err == nil {
			decisionID, _ := operation.IDForRequest(operation.KindDecision, options.requestID)
			for _, op := range dashboard.Operations {
				if op.ID == decisionID && op.Kind == operation.KindDecision && op.RequestID == options.requestID && op.Status.Terminal() {
					return dashboard, nil
				}
			}
		} else {
			lastErr = err
		}

		timer := time.NewTimer(5 * time.Second)
		select {
		case <-ctx.Done():
			timer.Stop()

			return snapshot.Dashboard{}, ctx.Err()
		case <-deadline.C:
			timer.Stop()

			if lastErr != nil {
				return snapshot.Dashboard{}, fmt.Errorf("%w: %w", errDecisionNotPublished, lastErr)
			}

			return snapshot.Dashboard{}, errDecisionNotPublished
		case <-timer.C:
		}
	}
}

func encodeOperatorEnvelope(envelope operation.Envelope) ([]byte, error) {
	if err := envelope.Validate(); err != nil {
		return nil, err
	}

	data, err := json.MarshalIndent(envelope, "", "  ")
	if err != nil {
		return nil, fmt.Errorf("encode operator envelope: %w", err)
	}

	return append(data, '\n'), nil
}
