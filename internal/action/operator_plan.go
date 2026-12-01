package action

import (
	"fmt"

	"github.com/clwsgruk/snapforge/internal/operation"
	"github.com/clwsgruk/snapforge/internal/snapshot"
)

// PublishedDecision finds the terminal decision matching the complete request
// in a verified published snapshot. It does not re-evaluate the decision.
func (r OperatorRequest) PublishedDecision(dashboard snapshot.Dashboard) (snapshot.Operation, error) {
	if err := r.validate(operation.KindDecision); err != nil {
		return snapshot.Operation{}, err
	}

	for _, item := range dashboard.Operations {
		if item.ID != r.OperationID {
			continue
		}

		if item.Kind == operation.KindDecision && item.Status.Terminal() && item.RequestID == r.RequestID &&
			item.Subject == r.Subject && item.Lineage == r.Lineage &&
			item.Intent != nil && *item.Intent == r.intent() {
			return item, nil
		}

		break
	}

	return snapshot.Operation{}, fmt.Errorf("%w: no matching published decision", ErrOperatorRequest)
}

// PlanApply checks whether the exact child of a published approval is pending
// or needs reconciliation. The apply phase performs the final authorization.
func PlanApply(dashboard snapshot.Dashboard, request OperatorRequest, applyID string) (bool, error) {
	expectedID, err := operation.IDForRequest(operation.KindApply, request.RequestID)
	if err != nil || expectedID != applyID {
		return false, fmt.Errorf("%w: invalid apply operation ID", errInvalidRequest)
	}

	decision, err := request.PublishedDecision(dashboard)
	if err != nil {
		return false, err
	}

	if decision.Outcome != operation.OutcomeApproved || !decision.Intent.Authorizes(decision.Outcome) {
		return false, nil
	}

	child, err := boundReservation(dashboard, Request{
		OperationID: expectedID, RequestID: request.RequestID, Action: request.Action,
		SubjectID: request.SubjectID, ExpectedBinding: request.ExpectedBinding, Subject: request.Subject, Lineage: request.Lineage,
	})
	if err != nil {
		return false, err
	}

	return child.Status == operation.StatusPending || child.Status.Terminal() && child.Outcome != "" && child.ApplyNeedsReconciliation(), nil
}
