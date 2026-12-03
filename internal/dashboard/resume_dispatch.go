package dashboard

import (
	"fmt"

	"github.com/clwsgruk/snapforge/internal/databranch"
	"github.com/clwsgruk/snapforge/internal/operation"
)

// resumeTarget accepts only the identical durable intent. Re-entering an apply
// under a new Actions run triggers inspection of remote facts, while re-entering
// a repair checks for an already registered run before dispatch.
func resumeTarget(view View, request DispatchRequest) (dispatchTarget, error) {
	decisionID, err := operation.IDForRequest(operation.KindDecision, request.RequestID)
	if err != nil {
		return dispatchTarget{}, fmt.Errorf("%w: %w", ErrActionRefused, err)
	}

	intent := operation.NewIntent(request.Action, request.SubjectID, request.BindingHash, request.Guidance)
	for _, op := range view.Operations {
		if op.ID != decisionID || op.Kind != operation.KindDecision || op.RequestID != request.RequestID {
			continue
		}

		if op.Intent == nil || *op.Intent != intent {
			return dispatchTarget{}, ErrRequestConflict
		}

		return resumeReservedChild(view, op, intent)
	}

	return dispatchTarget{}, fmt.Errorf("%w: no published decision matches the request", ErrActionRefused)
}

func resumeReservedChild(view View, decision Operation, intent operation.Intent) (dispatchTarget, error) {
	target := dispatchTarget{id: intent.SubjectID, subject: decision.Subject, lineage: decision.Lineage}

	var due bool

	switch decision.Outcome {
	case operation.OutcomeApproved:
		id, _ := operation.IDForRequest(operation.KindApply, decision.RequestID)
		for _, op := range view.Operations {
			if op.ID == id && op.RequestID == decision.RequestID && op.ApplyNeedsReconciliation() &&
				*op.Intent == intent && op.Subject == decision.Subject && op.Lineage == decision.Lineage {
				due = true

				break
			}
		}
	case operation.OutcomeRevisionRequested, operation.OutcomeRetryRequested:
		id, _ := operation.RepairIDForRequest(intent.Action, decision.RequestID)
		for _, op := range view.Operations {
			if op.ID == id && op.Kind == operation.KindRepair && op.RequestID == decision.RequestID &&
				op.Status == operation.StatusPending && len(op.Phases) == 0 &&
				op.Subject.Repository == decision.Subject.Repository && op.Subject.FindingID == decision.Subject.FindingID && op.Lineage == decision.Lineage {
				due = true

				break
			}
		}
	}

	if !due {
		return dispatchTarget{}, fmt.Errorf("%w: the published decision has no unresolved child", ErrActionRefused)
	}

	if intent.Action == operation.ActionRetry {
		return target, nil
	}

	for _, item := range view.PendingActions {
		if item.ID == intent.SubjectID && item.BindingHash == intent.ExpectedBinding && item.RequestID == decision.RequestID &&
			(item.State == databranch.ActionApproved || item.State == databranch.ActionInvalidated || item.State == databranch.ActionRevisionRequested) {
			target.review = item.Review

			return target, nil
		}
	}

	return dispatchTarget{}, fmt.Errorf("%w: the reserved action binding is unavailable", ErrActionRefused)
}
