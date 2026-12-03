package ledger

import (
	"github.com/clwsgruk/snapforge/internal/databranch"
	"github.com/clwsgruk/snapforge/internal/operation"
)

func (r *reduction) effectClaim(action databranch.PendingAction, parent string, owner *operation.ClaimOwner) databranch.Operation {
	subject := operation.Subject{Repository: action.Repository, FindingID: action.FindingID, ActionID: action.ID}
	intent := operation.NewIntent(operation.Action(action.Kind), action.ID, action.BindingHash, "")
	id, request := subject.AutomaticEffectIDs(intent.Action, action.RequestID)

	return databranch.Operation{
		ID: id, Kind: operation.KindApply, Status: operation.StatusPending, RequestID: request, Intent: &intent,
		Subject: subject,
		Lineage: operation.Lineage{ParentOperationID: parent}, CreatedAt: r.now, UpdatedAt: r.now,
		Phases: []databranch.Phase{}, Owner: owner,
	}
}
