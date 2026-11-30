// Package apply performs operator-authorized, credential-gated target effects.
package apply

import (
	"context"
	"errors"
	"fmt"
	"time"

	"github.com/clwsgruk/snapforge/internal/features/remediation"
	"github.com/clwsgruk/snapforge/internal/operation"
	"github.com/clwsgruk/snapforge/internal/snapshot"
)

var errInvalidRequest = errors.New("invalid apply dispatch")

// GitHub provides live target reads and writes for guarded effects.
type GitHub interface {
	Get(context.Context, string, any) error
	Do(context.Context, string, string, any) error
}

// Dependencies contains the target-only clients. A nil GitHub means the PAT is
// absent; no target client should be constructed in that case.
type Dependencies struct {
	GitHub       GitHub
	PullRequests PullRequestSubmitter
}

// PullRequestSubmitter opens or reuses an exact approved staging commit's PR.
type PullRequestSubmitter interface {
	Submit(context.Context, remediation.SubmitInput) (string, error)
}

// Request is the trusted decision workflow's binding for one apply run.
type Request struct {
	OperationID     string
	RequestID       string
	Action          operation.Action
	SubjectID       string
	ExpectedBinding string
	Actor           string
	Subject         operation.Subject
	Lineage         operation.Lineage
	Run             operation.Run
	OccurredAt      time.Time
}

// Execute rechecks the decision and current binding before performing one
// effect. A nil target GitHub records skipped-no-write-credential after all
// zero-credential policy checks have passed.
func Execute(ctx context.Context, dashboard snapshot.Dashboard, request Request, dependencies Dependencies) (operation.Envelope, error) {
	if err := validateRequest(request); err != nil {
		return operation.Envelope{}, err
	}

	for _, existing := range dashboard.Operations {
		if existing.Kind == operation.KindApply && existing.RequestID == request.RequestID {
			if existing.ID != request.OperationID || !existing.Status.Terminal() {
				return operation.Envelope{}, fmt.Errorf("%w: request ID has a conflicting or unfinished apply", errInvalidRequest)
			}

			request.Subject = existing.Subject
			request.Lineage = existing.Lineage

			envelope := result(request, existing.Outcome, existing.Reason, existing.OperatorRetryAllowed)
			envelope.Receipt = projectedReceipt(existing.Receipts)

			return envelope, nil
		}
	}

	action, outcome, reason := authorize(dashboard, request)
	if outcome != "" {
		return result(request, outcome, reason, false), nil
	}

	if dependencies.GitHub == nil {
		return result(request, operation.OutcomeSkippedNoWriteCredential, "skipped: no write credential", true), nil
	}

	switch request.Action {
	case operation.ActionApprove:
		return openPullRequest(ctx, dependencies.PullRequests, request, action)
	case operation.ActionRerun:
		return rerun(ctx, dependencies.GitHub, request, action)
	case operation.ActionCancel:
		return cancel(ctx, dependencies.GitHub, request, action)
	case operation.ActionNotify:
		return notify(ctx, dependencies.GitHub, request, action)
	default:
		return operation.Envelope{}, fmt.Errorf("%w: action %s has no apply handler", errInvalidRequest, request.Action)
	}
}

func validateRequest(request Request) error {
	operationID, err := operation.IDForRequest(operation.KindApply, request.RequestID)
	if err != nil || request.OperationID != operationID || !operation.ValidOperator(request.Actor) ||
		request.Run.Workflow != "apply.yml" || request.Run.ID <= 0 || request.Run.Attempt <= 0 || request.OccurredAt.IsZero() ||
		!operation.ValidIdentifier(request.SubjectID) || request.ExpectedBinding == "" || !operation.ValidIdentifier(request.ExpectedBinding) {
		return fmt.Errorf("%w: operation, actor, run, or binding", errInvalidRequest)
	}

	return nil
}

func authorize(dashboard snapshot.Dashboard, request Request) (snapshot.PendingAction, operation.Outcome, string) {
	decisionID, _ := operation.IDForRequest(operation.KindDecision, request.RequestID)
	approved := false

	for _, decision := range dashboard.Operations {
		if decision.ID == decisionID && decision.Kind == operation.KindDecision && decision.RequestID == request.RequestID &&
			decision.Outcome == operation.OutcomeApproved && decision.Subject == request.Subject && decision.Lineage == request.Lineage {
			approved = true

			break
		}
	}

	if !approved {
		return snapshot.PendingAction{}, operation.OutcomeStaleBinding, "stale binding: no matching approved decision is recorded"
	}

	if !controlAllowed(dashboard, request) {
		return snapshot.PendingAction{}, operation.OutcomeStaleBinding, "stale binding: action control was revoked before apply"
	}

	for _, action := range dashboard.PendingActions {
		if action.ID != request.SubjectID {
			continue
		}

		subject := operation.Subject{
			Repository: action.Repository, FindingID: action.FindingID, ProposalID: action.ProposalID, ActionID: action.ID,
		}
		lineage := operation.Lineage{ParentOperationID: action.OperationID}

		if action.BindingHash != request.ExpectedBinding || subject != request.Subject || lineage != request.Lineage {
			return action, operation.OutcomeStaleBinding, "stale binding: pending action changed before apply"
		}

		if !action.ExpiresAt.IsZero() && !request.OccurredAt.Before(action.ExpiresAt) || action.EvidenceStale {
			return action, operation.OutcomeExpired, "expired: proposal or evidence requires revalidation"
		}

		awaiting := action.State == snapshot.ActionPending || action.State == snapshot.ActionApproved
		if !awaiting && (action.State != snapshot.ActionSubmitted || action.RequestID != request.RequestID) ||
			action.State != snapshot.ActionPending && action.RequestID != request.RequestID {
			return action, operation.OutcomeStaleBinding, "stale binding: pending action is no longer awaiting this request"
		}

		return action, "", ""
	}

	return snapshot.PendingAction{}, operation.OutcomeStaleBinding, "stale binding: pending action is unavailable"
}

func controlAllowed(dashboard snapshot.Dashboard, request Request) bool {
	for _, control := range dashboard.AllowedControls {
		if control.Enabled && control.Action == string(request.Action) && control.SubjectID == request.SubjectID &&
			control.BindingHash == request.ExpectedBinding {
			return true
		}
	}

	return false
}

func result(request Request, outcome operation.Outcome, reason string, retryAllowed bool) operation.Envelope {
	run := request.Run

	return operation.Envelope{
		SchemaVersion: operation.SchemaVersion, EventID: operation.RequestEventID(operation.KindApply, request.OperationID, run),
		OperationID: request.OperationID, Kind: operation.KindApply, Run: &run, Status: outcome.Status(), Outcome: outcome,
		Reason: operation.Diagnostic(reason), OccurredAt: request.OccurredAt.UTC(), Subject: request.Subject,
		OperatorRetryAllowed: retryAllowed, Lineage: request.Lineage, RequestID: request.RequestID, Actor: request.Actor,
	}
}

func withReceipt(request Request, outcome operation.Outcome, reason string, receipt operation.EffectReceipt) operation.Envelope {
	receipt.RecordedAt = request.OccurredAt.UTC()
	envelope := result(request, outcome, reason, false)
	envelope.Receipt = &receipt

	return envelope
}

func projectedReceipt(receipts []snapshot.Receipt) *operation.EffectReceipt {
	if len(receipts) == 0 {
		return nil
	}

	projected := receipts[0]

	receipt := &operation.EffectReceipt{
		Effect: projected.Effect, Repository: projected.Repository, URL: projected.URL,
		Number: projected.Number, RecordedAt: projected.RecordedAt,
	}
	if projected.TargetRun != nil {
		receipt.TargetRun = &operation.EffectTargetRun{
			Repository: projected.TargetRun.Repository, ID: projected.TargetRun.ID, Attempt: projected.TargetRun.Attempt,
		}
	}

	return receipt
}
