package ledger

import (
	"errors"
	"strings"
	"testing"
	"time"

	"github.com/clwsgruk/snapforge/internal/databranch"
	"github.com/clwsgruk/snapforge/internal/operation"
)

func TestOperatorApprovalReservesAndProjectsExactlyOneEffect(t *testing.T) {
	t.Parallel()

	state, decision, effect := operatorEffectFixture()
	state, change := applyChange(t, state, decision)
	action := change.Dashboard.PendingActions[0]

	reservation, ok := state.Operations[effect.OperationID]
	if !ok || reservation.Operation.Status != operation.StatusPending || action.State != databranch.ActionApproved ||
		action.RequestID != decision.RequestID || len(change.Dashboard.AllowedControls) != 1 {
		t.Fatalf("approval did not reserve the exact effect: action=%+v reservation=%+v controls=%+v",
			action, reservation, change.Dashboard.AllowedControls)
	}

	duplicateDecision := decision
	duplicateDecision.EventID += "-duplicate"
	duplicateDecision.RequestID = "request-duplicate"
	duplicateDecision.OperationID, _ = operation.IDForRequest(operation.KindDecision, duplicateDecision.RequestID)

	if _, err := reduceEvents(state, duplicateDecision); !errors.Is(err, ErrBindingConflict) {
		t.Fatalf("competing approval error = %v", err)
	}

	for _, tc := range []struct {
		name   string
		mutate func(*operation.Envelope)
		want   error
	}{
		{"different approval", func(e *operation.Envelope) { e.Intent.ExpectedBinding = "sha256:" + strings.Repeat("b", 64) }, ErrBindingConflict},
		{"different action", func(e *operation.Envelope) {
			e.Intent.Action = operation.ActionCancel
			e.Receipt.Effect = operation.EffectCancel
		}, ErrBindingConflict},
		{"different attempt", func(e *operation.Envelope) {
			e.Receipt.TargetRun.Attempt = 2
			e.Receipt.URL = "https://github.com/snapcrafters/project/actions/runs/17/attempts/2"
		}, ErrBindingConflict},
		{"foreign repository", func(e *operation.Envelope) { e.Receipt.Repository = "snapcrafters/other" }, operation.ErrInvalid},
		{"missing receipt", func(e *operation.Envelope) { e.Receipt = nil }, operation.ErrInvalid},
	} {
		t.Run(tc.name, func(t *testing.T) {
			_, _, modified := operatorEffectFixture()
			tc.mutate(&modified)

			if _, err := reduceEvents(state, modified); !errors.Is(err, tc.want) {
				t.Fatalf("mutated effect error = %v, want %v", err, tc.want)
			}
		})
	}

	// The loader fetches the affected record, leaving the parent decision in the dashboard.
	delete(state.Operations, decision.OperationID)
	base := state

	state, result := applyChange(t, base, effect)
	if base.Dashboard.PendingActions[0].State != databranch.ActionApproved ||
		base.Operations[effect.OperationID].Operation.Status != operation.StatusPending {
		t.Fatal("recording the effect mutated its reduction base")
	}

	op := state.Operations[effect.OperationID].Operation
	if len(op.Receipts) != 1 || op.Receipts[0].URL != effect.Receipt.URL || result.Dashboard.PendingActions[0].State != databranch.ActionAcknowledged {
		t.Fatalf("effect receipt or resolved action missing: op=%+v actions=%+v", op, result.Dashboard.PendingActions)
	}

	_, replay := applyChange(t, state, effect)
	if !replay.Empty() {
		t.Fatalf("duplicate effect wrote %d records", len(replay.Records))
	}
}

func operatorEffectFixture() (State, operation.Envelope, operation.Envelope) {
	const (
		repository = "snapcrafters/project"
		request    = "request-one"
	)

	state := testBase()
	action := databranch.PendingAction{
		ID: "action-one", OperationID: "op-scan-first", Repository: repository, FindingID: "finding-one", State: databranch.ActionPending,
		BindingHash: "sha256:" + strings.Repeat("a", 64), Kind: string(operation.ActionRerun),
		Effect: &databranch.EffectBinding{
			Run: &operation.EffectTargetRun{Repository: repository, ID: 17, Attempt: 1}, HeadSHA: strings.Repeat("a", 40),
		},
	}
	state.Dashboard.PendingActions = []databranch.PendingAction{action}
	state.Dashboard.AllowedControls = []databranch.Control{
		{Action: string(operation.ActionRerun), SubjectID: action.ID, BindingHash: action.BindingHash, Enabled: true},
	}
	intent := operation.NewIntent(operation.ActionRerun, action.ID, action.BindingHash, "")
	run := operation.Run{Repository: "clwsgruk/snapforge", Workflow: "decision.yml", ID: 268, Attempt: 1}
	decision := operation.Envelope{
		SchemaVersion: operation.SchemaVersion, EventID: "evt-operator-decision", OperationID: "op-decision-" + request,
		Kind: operation.KindDecision, Run: &run, Status: operation.StatusSucceeded, Outcome: operation.OutcomeApproved,
		OccurredAt: testPublishTime.Add(-time.Minute), RequestID: request, Actor: operation.OperatorActor, Intent: &intent,
		Subject: operation.Subject{Repository: repository, FindingID: action.FindingID, ActionID: action.ID},
		Lineage: operation.Lineage{ParentOperationID: action.OperationID},
	}
	effect := decision
	effect.EventID, effect.OperationID = "evt-operator-apply", "op-apply-"+request
	effect.Kind, effect.Outcome, effect.OccurredAt = operation.KindApply, operation.OutcomeCompleted, testPublishTime
	effect.Receipt = &operation.EffectReceipt{
		Effect: operation.EffectRerun, Repository: repository, URL: "https://github.com/snapcrafters/project/actions/runs/17/attempts/1",
		TargetRun: &operation.EffectTargetRun{Repository: repository, ID: 17, Attempt: 1}, RecordedAt: testPublishTime,
	}

	return state, decision, effect
}

func TestReadOnlyEffectReceiptSupersedesMaintenanceRecovery(t *testing.T) {
	t.Parallel()

	state, decision, effect := operatorEffectFixture()
	state, _ = applyChange(t, state, decision)

	recorder := operation.Run{Repository: effect.Run.Repository, Workflow: operation.MaintenanceWorkflow, ID: 300, Attempt: 1}

	recovered, err := operation.RecoverClaim(operation.Expected{
		OperationID: effect.OperationID, Kind: operation.KindApply, Run: *effect.Run, RecordedBy: &recorder,
		Subject: effect.Subject, Lineage: effect.Lineage, RequestID: effect.RequestID, OccurredAt: testPublishTime,
	}, operation.OutcomeUnknown, operation.RecoveryEffect, "")
	if err != nil {
		t.Fatalf("construct recovery: %v", err)
	}

	state, fallback := applyChange(t, state, recovered)

	if fallback.Dashboard.PendingActions[0].State != databranch.ActionApproved {
		t.Fatalf("ambiguous effect lost the approval: %+v", fallback.Dashboard.PendingActions)
	}

	run := *effect.Run
	run.ID = 301
	effect.Run, effect.EventID = &run, "evt-confirmed-reconcile"
	effect.Outcome, effect.Status = operation.OutcomeAlreadyApplied, operation.StatusSucceeded
	state, result := applyChange(t, state, effect)
	op := state.Operations[effect.OperationID].Operation

	if op.Outcome != operation.OutcomeAlreadyApplied || len(op.Receipts) != 1 ||
		result.Dashboard.PendingActions[0].State != databranch.ActionAcknowledged {
		t.Fatalf("reconciliation did not publish the verified receipt: %+v", op)
	}
}
