package dashboard

import (
	"fmt"

	"github.com/clwsgruk/snapforge/internal/databranch"
	"github.com/clwsgruk/snapforge/internal/operation"
)

// resumeRun re-enters only the unresolved child's failed jobs so successful
// producers retain their original handoff to an interrupted publisher.
func (d *Dispatcher) resumeRun(view View, requestID, decisionID string, intent operation.Intent) (int64, error) {
	for _, op := range view.Operations {
		if op.ID != decisionID || op.Kind != operation.KindDecision || op.RequestID != requestID {
			continue
		}

		if op.Intent == nil || *op.Intent != intent {
			return 0, ErrRequestConflict
		}

		child := resumeReservedChild(view, op, intent)
		if child == nil || child.Owner == nil || child.Owner.Validate() != nil || child.Owner.Run.Repository != d.repository || child.Owner.Run.Workflow != "decision.yml" || child.Owner.Ref != operation.ControllerRef {
			return 0, fmt.Errorf("%w: no unresolved child with a verified decision run", ErrActionRefused)
		}

		return child.Owner.Run.ID, nil
	}

	return 0, fmt.Errorf("%w: no published decision matches the request", ErrActionRefused)
}

func resumeReservedChild(view View, decision Operation, intent operation.Intent) *Operation {
	if !intent.Authorizes(decision.Outcome) || !reservedBinding(view, decision.RequestID, intent) {
		return nil
	}

	switch decision.Outcome {
	case operation.OutcomeApproved:
		id, _ := operation.IDForRequest(operation.KindApply, decision.RequestID)

		for i := range view.Operations {
			op := &view.Operations[i]
			if op.ID == id && op.RequestID == decision.RequestID && op.ApplyNeedsReconciliation() &&
				*op.Intent == intent && op.Subject == decision.Subject && op.Lineage == decision.Lineage {
				return op
			}
		}
	case operation.OutcomeRevisionRequested, operation.OutcomeRetryRequested:
		id, _ := operation.RepairIDForRequest(intent.Action, decision.RequestID)

		for i := range view.Operations {
			op := &view.Operations[i]
			if op.ID == id && op.Kind == operation.KindRepair && op.RequestID == decision.RequestID &&
				op.Status == operation.StatusPending && len(op.Phases) == 0 &&
				op.Subject.Repository == decision.Subject.Repository && op.Subject.FindingID == decision.Subject.FindingID && op.Lineage == decision.Lineage {
				return op
			}
		}
	}

	return nil
}

func reservedBinding(view View, requestID string, intent operation.Intent) bool {
	if intent.Action == operation.ActionRetry {
		return true
	}

	for _, item := range view.PendingActions {
		if item.ID == intent.SubjectID && item.BindingHash == intent.ExpectedBinding && item.RequestID == requestID &&
			(item.State == databranch.ActionApproved || item.State == databranch.ActionInvalidated || item.State == databranch.ActionRevisionRequested) {
			return true
		}
	}

	return false
}
