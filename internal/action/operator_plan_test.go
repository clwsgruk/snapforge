package action

import (
	"errors"
	"testing"

	"github.com/clwsgruk/snapforge/internal/operation"
	"github.com/clwsgruk/snapforge/internal/snapshot"
)

func TestPlanApplyUsesExactPublishedDecisionAndReservation(t *testing.T) {
	t.Parallel()

	tests := []struct {
		name    string
		change  func(*snapshot.Operation, *snapshot.Operation)
		wantDue bool
		wantErr error
	}{
		{name: "pending", wantDue: true},
		{name: "provisional cancellation", wantDue: true, change: func(_, child *snapshot.Operation) {
			child.Status, child.Outcome = operation.OutcomeCancelled.Status(), operation.OutcomeCancelled
		}},
		{name: "provisional unknown", wantDue: true, change: func(_, child *snapshot.Operation) {
			child.Status, child.Outcome = operation.OutcomeUnknown.Status(), operation.OutcomeUnknown
		}},
		{name: "completed", change: func(_, child *snapshot.Operation) {
			child.Status, child.Outcome = operation.OutcomeCompleted.Status(), operation.OutcomeCompleted
		}},
		{name: "unapproved", change: func(decision, _ *snapshot.Operation) { decision.Outcome = operation.OutcomeRejected }},
		{name: "stale", change: func(decision, _ *snapshot.Operation) { decision.Outcome = operation.OutcomeStaleBinding }},
		{name: "expired", change: func(decision, _ *snapshot.Operation) { decision.Outcome = operation.OutcomeExpired }},
		{name: "decision lineage", wantErr: ErrOperatorRequest, change: func(decision, _ *snapshot.Operation) {
			decision.Lineage.ParentOperationID = "op-old"
		}},
		{name: "child subject", wantErr: errInvalidRequest, change: func(_, child *snapshot.Operation) {
			child.Subject.ActionID = "action-other"
		}},
		{name: "child intent", wantErr: errInvalidRequest, change: func(_, child *snapshot.Operation) {
			intent := *child.Intent
			intent.ExpectedBinding = "old-binding"
			child.Intent = &intent
		}},
	}
	for _, test := range tests {
		t.Run(test.name, func(t *testing.T) {
			request, dashboard := operatorPlanFixture()

			decision, child := &dashboard.Operations[0], &dashboard.Operations[1]
			if test.change != nil {
				test.change(decision, child)
			}

			due, err := PlanApply(dashboard, request, child.ID)
			if due != test.wantDue || !errors.Is(err, test.wantErr) {
				t.Errorf("plan = (%t, %v), want (%t, %v)", due, err, test.wantDue, test.wantErr)
			}
		})
	}
}

func operatorPlanFixture() (OperatorRequest, snapshot.Dashboard) {
	request := OperatorRequest{
		SchemaVersion: operatorRequestSchema,
		OperationID:   "op-decision-req-plan", RequestID: "req-plan",
		Action: operation.ActionRerun, SubjectID: "action-one", ExpectedBinding: "binding-one", Actor: operation.OperatorActor,
		Subject: operation.Subject{Repository: "snapcrafters/example", FindingID: "finding-one", ActionID: "action-one"},
		Lineage: operation.Lineage{ParentOperationID: "op-predecessor"},
	}
	intent := request.intent()
	decision := snapshot.Operation{
		ID: request.OperationID, Kind: operation.KindDecision, Outcome: operation.OutcomeApproved, Status: operation.StatusSucceeded,
		Subject: request.Subject, Lineage: request.Lineage, Intent: &intent, RequestID: request.RequestID,
	}
	child := snapshot.Operation{
		ID: "op-apply-req-plan", Kind: operation.KindApply, Status: operation.StatusPending,
		Subject: request.Subject, Lineage: request.Lineage, Intent: &intent, RequestID: request.RequestID,
	}

	return request, snapshot.Dashboard{Operations: []snapshot.Operation{decision, child}}
}
