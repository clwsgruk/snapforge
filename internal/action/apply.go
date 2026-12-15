// Package action evaluates operator decisions and applies guarded monitor and operator effects.
package action

import (
	"context"
	"errors"
	"fmt"
	"time"

	"github.com/clwsgruk/snapforge/internal/databranch"
	"github.com/clwsgruk/snapforge/internal/operation"
)

var errInvalidRequest = errors.New("invalid apply dispatch")

// GitHub provides live target reads and writes for guarded effects.
type GitHub interface {
	Get(context.Context, string, any) error
	Do(context.Context, string, string, any) error
}

type effectClients struct {
	GitHub       GitHub
	PullRequests *GitHubPullRequests
}

// Request binds an apply operation to its reserved target and controller run.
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

// executeOperatorClaim checks the signed decision and the current
// action after ExecuteClaim has verified the reservation and its owner.
func executeOperatorClaim(ctx context.Context, dashboard databranch.Dashboard, reservation databranch.Operation, request Request, dependencies effectClients) (operation.Envelope, error) {
	reconcile := !freshEffectClaim(reservation, request.Run)

	action, outcome, reason := authorize(dashboard, request, reconcile)
	if outcome != "" {
		if reconcile {
			return operation.Envelope{}, fmt.Errorf("%w: %s", errUnobservedEffect, reason)
		}

		return result(request, outcome, reason, false), nil
	}

	if reconcile {
		return reconcileEffect(ctx, dependencies, request, action, reservation.CreatedAt)
	}

	if dependencies.GitHub == nil {
		return result(request, operation.OutcomeSkippedNoWriteCredential, "skipped: no write credential", true), nil
	}

	switch request.Action {
	case operation.ActionApprove:
		return openPullRequest(ctx, dependencies.PullRequests, request, action, dashboard)
	case operation.ActionCancel:
		return cancel(ctx, dependencies.GitHub, request, action)
	case operation.ActionEnable, operation.ActionRerun, operation.ActionNotify:
		return executeWorkflowEffect(ctx, dependencies.GitHub, request, action)
	default:
		return operation.Envelope{}, fmt.Errorf("%w: action %s has no apply handler", errInvalidRequest, request.Action)
	}
}

func authorize(dashboard databranch.Dashboard, request Request, reconcile bool) (databranch.PendingAction, operation.Outcome, string) {
	decisionID, _ := operation.IDForRequest(operation.KindDecision, request.RequestID)
	approved := false

	for _, decision := range dashboard.Operations {
		if decision.ID == decisionID && decision.Kind == operation.KindDecision && decision.RequestID == request.RequestID &&
			decision.Outcome == operation.OutcomeApproved && decision.Subject == request.Subject && decision.Lineage == request.Lineage &&
			decision.Intent != nil && *decision.Intent == request.intent() {
			approved = true

			break
		}
	}

	if !approved {
		return databranch.PendingAction{}, operation.OutcomeStaleBinding, "stale binding: no matching approved decision is recorded"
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

		if request.Action == operation.ActionEnable && (action.Kind != string(request.Action) || (!reconcile && !databranch.AutomaticEffectCurrent(dashboard, action))) {
			return action, operation.OutcomeStaleBinding, "the latest observation no longer identifies the bound inactive workflow"
		}

		if !reconcile && request.Action == operation.ActionRerun &&
			(action.Kind != string(request.Action) || !databranch.AutomaticEffectCurrent(dashboard, action)) {
			return action, operation.OutcomeStaleBinding, "the latest observation no longer authorizes the bound rerun"
		}

		if !reconcile && request.Action == operation.ActionApprove &&
			!databranch.CanRepair(dashboard.Findings, dashboard.Classifications, action.Repository, action.FindingID) {
			return action, operation.OutcomeStaleBinding, "stale binding: the latest classification does not authorize application of this repair"
		}

		if !reconcile && ((!action.ExpiresAt.IsZero() && !request.OccurredAt.Before(action.ExpiresAt)) || action.EvidenceStale) {
			return action, operation.OutcomeExpired, "expired: proposal or evidence requires revalidation"
		}

		available := action.State == databranch.ActionApproved || (reconcile && action.State == databranch.ActionInvalidated)
		if !available || action.RequestID != request.RequestID {
			return action, operation.OutcomeStaleBinding, "stale binding: pending action is no longer awaiting this request"
		}

		return action, "", ""
	}

	return databranch.PendingAction{}, operation.OutcomeStaleBinding, "stale binding: pending action is unavailable"
}

func (r Request) intent() operation.Intent {
	return operation.NewIntent(r.Action, r.SubjectID, r.ExpectedBinding, "")
}

func result(request Request, outcome operation.Outcome, reason string, retryAllowed bool) operation.Envelope {
	run := request.Run
	intent := request.intent()

	return operation.Envelope{
		SchemaVersion: operation.SchemaVersion, EventID: operation.RequestEventID(operation.KindApply, request.OperationID, run),
		OperationID: request.OperationID, Kind: operation.KindApply, Run: &run, Status: outcome.Status(), Outcome: outcome,
		Reason: operation.Diagnostic(reason), OccurredAt: request.OccurredAt.UTC(), Subject: request.Subject,
		OperatorRetryAllowed: retryAllowed, Lineage: request.Lineage, RequestID: request.RequestID, Actor: request.Actor, Intent: &intent,
	}
}

func withReceipt(request Request, outcome operation.Outcome, reason string, receipt operation.EffectReceipt) operation.Envelope {
	receipt.RecordedAt = request.OccurredAt.UTC()
	envelope := result(request, outcome, reason, false)
	envelope.Receipt = &receipt

	return envelope
}

func projectedReceipt(receipts []operation.EffectReceipt) *operation.EffectReceipt {
	if len(receipts) == 0 {
		return nil
	}

	receipt := receipts[0]
	if receipt.TargetRun != nil {
		target := *receipt.TargetRun
		receipt.TargetRun = &target
	}

	return &receipt
}
