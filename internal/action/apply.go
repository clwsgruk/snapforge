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

// Dependencies contains the target-only clients. A nil GitHub means the PAT is
// absent; no target client should be constructed in that case.
type Dependencies struct {
	GitHub       GitHub
	PullRequests PullRequestSubmitter
}

// PullRequestSubmitter opens or reuses an exact approved staging commit's PR.
type PullRequestSubmitter interface {
	Submit(context.Context, SubmitInput) (string, error)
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

// Execute checks the reservation and live target. Only the reserving attempt
// may write. Later attempts can reconcile an uncertain effect. An authorized
// write without a GitHub client records skipped-no-write-credential.
func Execute(ctx context.Context, dashboard databranch.Dashboard, request Request, dependencies Dependencies) (operation.Envelope, error) {
	if err := validateRequest(request); err != nil {
		return operation.Envelope{}, err
	}

	reservation, err := boundReservation(dashboard, request)
	if err != nil {
		return operation.Envelope{}, err
	}

	if reservation.Status.Terminal() && !reservation.ApplyNeedsReconciliation() {
		envelope := result(request, reservation.Outcome, reservation.Reason, reservation.OperatorRetryAllowed)
		envelope.Receipt = projectedReceipt(reservation.Receipts)

		return envelope, nil
	}

	reconcile := !sameReservedRun(reservation, request.Run)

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

// RecheckApprovalForWrite verifies the exact reservation and latest finding
// immediately before opening a pull request.
func RecheckApprovalForWrite(dashboard databranch.Dashboard, request Request, now time.Time) error {
	if request.Action != operation.ActionApprove {
		return ErrApprovalNoLongerCurrent
	}

	request.OccurredAt = now.UTC()

	reservation, err := boundReservation(dashboard, request)
	if err != nil || !sameReservedRun(reservation, request.Run) {
		return ErrApprovalNoLongerCurrent
	}

	_, outcome, _ := authorize(dashboard, request, false)
	switch outcome {
	case "":
		return nil
	case operation.OutcomeExpired:
		return ErrApprovalExpired
	default:
		return ErrApprovalNoLongerCurrent
	}
}

func boundReservation(dashboard databranch.Dashboard, request Request) (databranch.Operation, error) {
	for _, existing := range dashboard.Operations {
		if existing.ID != request.OperationID {
			continue
		}

		if existing.Kind != operation.KindApply || existing.RequestID != request.RequestID ||
			existing.Intent == nil || *existing.Intent != request.intent() ||
			existing.Subject != request.Subject || existing.Lineage != request.Lineage {
			break
		}

		return existing, nil
	}

	return databranch.Operation{}, fmt.Errorf("%w: no matching effect reservation", errInvalidRequest)
}

func sameReservedRun(reservation databranch.Operation, run operation.Run) bool {
	if reservation.Owner != nil {
		return reservation.Owner.Authorizes(run) && freshEffectClaim(reservation, run)
	}

	if reservation.Status != operation.StatusPending {
		return false
	}

	for _, phase := range reservation.Phases {
		if phase.Status == databranch.PhaseQueued && phase.Run == run {
			return true
		}
	}

	return false
}

func validateRequest(request Request) error {
	operationID, err := operation.IDForRequest(operation.KindApply, request.RequestID)
	if err != nil || request.OperationID != operationID || !operation.ValidOperator(request.Actor) ||
		(request.Run.Workflow != "decision.yml" && request.Run.Workflow != "apply.yml") || request.Run.ID <= 0 || request.Run.Attempt <= 0 || request.OccurredAt.IsZero() ||
		request.intent().Validate(operation.KindApply) != nil {
		return fmt.Errorf("%w: operation, actor, run, or binding", errInvalidRequest)
	}

	return nil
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
