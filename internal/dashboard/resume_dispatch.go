package dashboard

import (
	"fmt"

	"github.com/clwsgruk/snapforge/internal/databranch"
	"github.com/clwsgruk/snapforge/internal/operation"
)

func resumeTarget(view View, request DispatchRequest) (string, error) {
	decisionID, err := operation.IDForRequest(operation.KindDecision, request.RequestID)
	if err != nil {
		return "", fmt.Errorf("%w: %w", ErrActionRefused, err)
	}

	intent := operation.NewIntent(request.Action, request.SubjectID, request.BindingHash, request.Guidance)
	for _, op := range view.Operations {
		if op.ID != decisionID || op.Kind != operation.KindDecision || op.RequestID != request.RequestID {
			continue
		}

		if op.Intent == nil || *op.Intent != intent {
			return "", ErrRequestConflict
		}

		return resumeReservedChild(view, op, intent)
	}

	return "", fmt.Errorf("%w: no published decision matches the request", ErrActionRefused)
}

func resumeReservedChild(view View, decision Operation, intent operation.Intent) (string, error) {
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
		return "", fmt.Errorf("%w: the published decision has no unresolved child", ErrActionRefused)
	}

	if intent.Action == operation.ActionRetry {
		return intent.SubjectID, nil
	}

	for _, item := range view.PendingActions {
		if item.ID == intent.SubjectID && item.BindingHash == intent.ExpectedBinding && item.RequestID == decision.RequestID &&
			(item.State == databranch.ActionApproved || item.State == databranch.ActionInvalidated || item.State == databranch.ActionRevisionRequested) {
			return intent.SubjectID, nil
		}
	}

	return "", fmt.Errorf("%w: the reserved action binding is unavailable", ErrActionRefused)
}
