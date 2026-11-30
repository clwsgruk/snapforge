// Package decision binds operator requests to publisher-produced actions.
package decision

import (
	"errors"
	"fmt"
	"time"

	"github.com/clwsgruk/snapforge/internal/operation"
	"github.com/clwsgruk/snapforge/internal/snapshot"
)

var errInvalidRequest = errors.New("invalid decision dispatch")

// Request is the independently validated dispatch binding for one decision run.
type Request struct {
	OperationID     string
	RequestID       string
	Action          operation.Action
	SubjectID       string
	ExpectedBinding string
	Guidance        string
	Actor           string
	Subject         operation.Subject
	Lineage         operation.Lineage
	Run             operation.Run
	OccurredAt      time.Time
}

// Evaluate returns a terminal decision envelope. A replay returns the original
// recorded outcome before consulting current bindings; a new stale or expired
// request is rejected without authorizing any apply operation.
func Evaluate(dashboard snapshot.Dashboard, request Request) (operation.Envelope, error) {
	if err := validateRequest(request); err != nil {
		return operation.Envelope{}, err
	}

	for _, existing := range dashboard.Operations {
		if existing.Kind == operation.KindDecision && existing.RequestID == request.RequestID {
			if existing.ID != request.OperationID || !existing.Status.Terminal() || existing.Intent == nil ||
				*existing.Intent != request.intent() || existing.Subject != request.Subject || existing.Lineage != request.Lineage {
				return operation.Envelope{}, fmt.Errorf("%w: request ID has a conflicting or unfinished operation", errInvalidRequest)
			}

			return result(request, existing.Outcome, existing.Reason, existing.OperatorRetryAllowed), nil
		}
	}

	_, _, outcome, reason := bind(dashboard, request)

	return result(request, outcome, reason, false), nil
}

func validateRequest(request Request) error {
	operationID, err := operation.IDForRequest(operation.KindDecision, request.RequestID)
	if err != nil || request.OperationID != operationID || request.intent().Validate(operation.KindDecision) != nil ||
		!operation.ValidOperator(request.Actor) || request.Run.Workflow != "decision.yml" || request.Run.ID <= 0 || request.Run.Attempt <= 0 ||
		request.OccurredAt.IsZero() || !operation.ValidIdentifier(request.SubjectID) ||
		request.ExpectedBinding != "" && !operation.ValidIdentifier(request.ExpectedBinding) ||
		!operation.IsDiagnostic(request.Guidance) || request.Action == operation.ActionRevise && request.Guidance == "" ||
		request.Action != operation.ActionRevise && request.Guidance != "" {
		return fmt.Errorf("%w: operation, action, actor, run, or binding", errInvalidRequest)
	}

	return nil
}

func bind(dashboard snapshot.Dashboard, request Request) (operation.Subject, operation.Lineage, operation.Outcome, string) {
	if (request.Action == operation.ActionRetry || request.Action == operation.ActionRevise || request.Action == operation.ActionApprove) &&
		!snapshot.CanRepair(dashboard.Findings, dashboard.Classifications, request.Subject.Repository, request.Subject.FindingID) {
		return request.Subject, request.Lineage, operation.OutcomeStaleBinding, "stale binding: the latest classification does not authorize repair"
	}

	if !controlAllowed(dashboard, request) {
		return request.Subject, request.Lineage, operation.OutcomeStaleBinding, "stale binding: action is not an enabled control"
	}

	for _, action := range dashboard.PendingActions {
		if action.ID != request.SubjectID {
			continue
		}

		subject := operation.Subject{
			Repository: action.Repository, FindingID: action.FindingID, ProposalID: action.ProposalID, ActionID: action.ID,
		}
		lineage := operation.Lineage{ParentOperationID: action.OperationID}

		if subject != request.Subject || lineage != request.Lineage || action.BindingHash != request.ExpectedBinding || action.BindingHash == "" {
			return subject, lineage, operation.OutcomeStaleBinding, "stale binding: pending action inputs changed"
		}

		if request.Action != operation.ActionReject &&
			((!action.ExpiresAt.IsZero() && !request.OccurredAt.Before(action.ExpiresAt)) || action.EvidenceStale) {
			return subject, lineage, operation.OutcomeExpired, "expired: proposal or evidence requires revalidation"
		}

		if action.State != snapshot.ActionPending && (action.State != snapshot.ActionSubmitted || action.RequestID != request.RequestID) {
			return subject, lineage, operation.OutcomeStaleBinding, "stale binding: pending action is no longer awaiting this request"
		}

		if request.Action == operation.ActionApprove && (action.ProposalID == "" || action.Review == nil) {
			return subject, lineage, operation.OutcomeStaleBinding, "stale binding: exact proposal review is unavailable"
		}

		if request.Action == operation.ActionRevise && (action.Review == nil || !revisionEligible(dashboard, action.OperationID)) {
			return subject, lineage, operation.OutcomeStaleBinding, "stale binding: revision has no bound base or remaining iteration budget"
		}

		return subject, lineage, outcomeFor(request.Action), reasonFor(request.Action)
	}

	if request.Action == operation.ActionRetry && request.ExpectedBinding == "" {
		for _, op := range dashboard.Operations {
			if op.ID == request.SubjectID && op.Kind == operation.KindRepair && op.Status.Terminal() && op.OperatorRetryAllowed &&
				op.Subject == request.Subject && request.Lineage.RetryOf == op.ID {
				return op.Subject, operation.Lineage{RetryOf: op.ID}, operation.OutcomeRetryRequested, "operator retry authorized with a fresh repair budget"
			}
		}
	}

	return request.Subject, request.Lineage, operation.OutcomeStaleBinding, "stale binding: subject is not an eligible pending action"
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

func revisionEligible(dashboard snapshot.Dashboard, operationID string) bool {
	for _, op := range dashboard.Operations {
		if op.ID != operationID || op.Kind != operation.KindRepair {
			continue
		}

		used := len(op.Attempts)
		if op.Budget != nil {
			used = op.Budget.UsedIterations
		}

		return used >= 1 && used < operation.MaxRepairIterations
	}

	return false
}

func outcomeFor(action operation.Action) operation.Outcome {
	switch action {
	case operation.ActionReject:
		return operation.OutcomeRejected
	case operation.ActionRevise:
		return operation.OutcomeRevisionRequested
	case operation.ActionRetry:
		return operation.OutcomeRetryRequested
	default:
		return operation.OutcomeApproved
	}
}

func reasonFor(action operation.Action) string {
	switch action {
	case operation.ActionApprove:
		return "operator approved the exact proposal binding"
	case operation.ActionReject:
		return "operator rejected the exact proposal binding"
	case operation.ActionRevise:
		return "operator requested a bound repair revision"
	case operation.ActionRetry:
		return "operator requested a linked repair retry"
	case operation.ActionRerun:
		return "operator approved the bound workflow rerun"
	case operation.ActionCancel:
		return "operator approved cancellation of the bound workflow run"
	case operation.ActionNotify:
		return "operator approved the bound participation-checked FYI"
	default:
		return "operator decision recorded"
	}
}

func result(request Request, outcome operation.Outcome, reason string, retryAllowed bool) operation.Envelope {
	run := request.Run
	intent := request.intent()

	return operation.Envelope{
		SchemaVersion: operation.SchemaVersion, EventID: operation.RequestEventID(operation.KindDecision, request.OperationID, run),
		OperationID: request.OperationID, Kind: operation.KindDecision, Run: &run, Status: outcome.Status(), Outcome: outcome,
		Reason: operation.Diagnostic(reason), OccurredAt: request.OccurredAt.UTC(), Subject: request.Subject,
		OperatorRetryAllowed: retryAllowed, Lineage: request.Lineage, RequestID: request.RequestID, Actor: request.Actor, Intent: &intent,
	}
}

func (r Request) intent() operation.Intent {
	return operation.NewIntent(r.Action, r.SubjectID, r.ExpectedBinding, r.Guidance)
}
