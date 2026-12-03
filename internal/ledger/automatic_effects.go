package ledger

import (
	"github.com/clwsgruk/snapforge/internal/databranch"
	"github.com/clwsgruk/snapforge/internal/operation"
)

func (r *reduction) reserveEffect(index int, scan *databranch.Scan, owner *operation.ClaimOwner) (databranch.Operation, error) {
	dashboard := &r.state.Dashboard
	action := dashboard.PendingActions[index]

	id, request := operation.AutomaticEffectIDs(action.Repository, action.FindingID)
	if _, exists := r.state.Operations[id]; exists {
		return databranch.Operation{}, nil
	}

	intent := operation.NewIntent(operation.Action(action.Kind), action.ID, action.BindingHash, "")
	child := databranch.Operation{
		ID: id, Kind: operation.KindApply, Status: operation.StatusPending, RequestID: request, Intent: &intent,
		Subject: operation.Subject{Repository: action.Repository, FindingID: action.FindingID, ActionID: action.ID},
		Lineage: operation.Lineage{ParentOperationID: scan.OperationID}, CreatedAt: r.now, UpdatedAt: r.now,
		Phases: []databranch.Phase{}, Owner: owner,
	}

	action.State, action.RequestID, action.OperationID, action.SubmittedAt = databranch.ActionSubmitted, request, scan.OperationID, r.now
	dashboard.PendingActions[index] = action

	return child, r.storeClaim(child)
}
