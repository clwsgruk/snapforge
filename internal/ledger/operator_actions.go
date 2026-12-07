package ledger

import (
	"fmt"

	"github.com/clwsgruk/snapforge/internal/databranch"
	"github.com/clwsgruk/snapforge/internal/operation"
)

// checkOperatorEvent re-evaluates the approval against the same head that will
// record it. Concurrent scans and competing decisions cannot authorize a stale
// or already reserved action.
func (r *reduction) checkOperatorEvent(event operation.Envelope) error {
	if event.RecoveryPhase != "" {
		return nil // Protected recovery already checked the exact durable owner and operation.
	}

	if operation.UsesAutomaticEffectNamespace(event.OperationID) {
		return r.checkDirectAutomaticEffect(r.state.Operations[event.OperationID], event)
	}

	if event.IsRecovered() || (event.Kind != operation.KindApply && event.Kind != operation.KindDecision) {
		return nil
	}

	intent := event.Intent
	if intent == nil {
		return fmt.Errorf("%w: operator event has no bound intent", ErrBindingConflict)
	}

	expectedID, err := operation.IDForRequest(event.Kind, event.RequestID)
	if err != nil || expectedID != event.OperationID {
		return fmt.Errorf("%w: operator event does not have its deterministic identity", ErrBindingConflict)
	}

	if previous, exists := r.state.Operations[event.OperationID]; exists && previous.Operation.Status.Terminal() &&
		(event.Kind != operation.KindApply || !supersedesRecovery(previous, event)) {
		return checkOperationBinding(previous.Operation, event)
	}

	index := r.actionIndex(intent.SubjectID)
	if event.Kind == operation.KindApply {
		return r.checkApplyReservation(event, index)
	}

	if !intent.Authorizes(event.Outcome) {
		switch event.Outcome {
		case operation.OutcomeExpired, operation.OutcomeStaleBinding, operation.OutcomeWorkerError, operation.OutcomeCancelled:
			return nil
		default:
			return fmt.Errorf("%w: incompatible operator decision outcome", ErrBindingConflict)
		}
	}

	if !r.controlEnabled(*intent) {
		return fmt.Errorf("%w: decision no longer matches an enabled control", ErrBindingConflict)
	}

	if intent.Action.RepairReview() && intent.ExpectedBinding == "" {
		parent, ok := r.state.Operations[intent.SubjectID]
		if !ok || parent.Operation.Kind != operation.KindRepair || !parent.Operation.Status.Terminal() || !parent.Operation.OperatorRetryAllowed ||
			parent.Operation.Subject != event.Subject || event.Lineage != (operation.Lineage{RetryOf: intent.SubjectID}) {
			return fmt.Errorf("%w: decision parent differs from the authorized repair", ErrBindingConflict)
		}

		return nil
	}

	if index < 0 {
		return fmt.Errorf("%w: decision matches no pending action", ErrBindingConflict)
	}

	dashboard := r.state.Dashboard

	action := dashboard.PendingActions[index]
	if (intent.Action == operation.ActionApprove || intent.Action == operation.ActionRevise) &&
		!databranch.CanRepair(dashboard.Findings, dashboard.Classifications, action.Repository, action.FindingID) {
		return fmt.Errorf("%w: the current finding does not authorize approval or revision", ErrBindingConflict)
	}

	if action.State != databranch.ActionPending || !matchesAction(action, event) ||
		(intent.Action != operation.ActionReject && expiredAction(action, r.now)) {
		return fmt.Errorf("%w: decision matches no current pending action", ErrBindingConflict)
	}

	return nil
}

func (r *reduction) controlEnabled(intent operation.Intent) bool {
	for _, control := range r.state.Dashboard.AllowedControls {
		if control.Enabled && control.Action == string(intent.Action) && control.SubjectID == intent.SubjectID &&
			control.BindingHash == intent.ExpectedBinding {
			return true
		}
	}

	return false
}

func (r *reduction) checkApplyReservation(event operation.Envelope, index int) error {
	decisionID, _ := operation.IDForRequest(operation.KindDecision, event.RequestID)
	record, exists := r.state.Operations[decisionID]

	if event.Outcome == operation.OutcomeStaleBinding && (!exists || record.Operation.Outcome != operation.OutcomeApproved) {
		return nil // A refused apply may report the absence of an approval.
	}

	if !exists || record.Operation.Outcome != operation.OutcomeApproved || record.Operation.Intent == nil ||
		*record.Operation.Intent != *event.Intent || record.Operation.Subject != event.Subject ||
		record.Operation.Lineage != event.Lineage || index < 0 {
		return fmt.Errorf("%w: apply has no matching approved decision", ErrBindingConflict)
	}

	action := r.state.Dashboard.PendingActions[index]
	if action.RequestID != event.RequestID || !matchesAction(action, event) {
		return fmt.Errorf("%w: apply differs from the reserved action", ErrBindingConflict)
	}

	if event.Receipt != nil && !receiptMatchesAction(*event.Receipt, action) {
		return fmt.Errorf("%w: effect receipt differs from the reserved action", ErrBindingConflict)
	}

	return nil
}

func (r *reduction) actionIndex(id string) int {
	for index, action := range r.state.Dashboard.PendingActions {
		if action.ID == id {
			return index
		}
	}

	return -1
}

func matchesAction(action databranch.PendingAction, event operation.Envelope) bool {
	return event.Subject == (operation.Subject{
		Repository: action.Repository, FindingID: action.FindingID, ProposalID: action.ProposalID, ActionID: action.ID,
	}) && event.Lineage == (operation.Lineage{ParentOperationID: action.OperationID}) &&
		event.Intent.ExpectedBinding == action.BindingHash
}

func receiptMatchesAction(receipt operation.EffectReceipt, action databranch.PendingAction) bool {
	if receipt.TargetRun != nil {
		return action.Effect != nil && action.Effect.Run != nil &&
			*receipt.TargetRun == operation.EffectTargetRun(*action.Effect.Run)
	}

	if receipt.Effect == operation.EffectEnable {
		return action.Effect != nil && action.Effect.WorkflowID == receipt.WorkflowID && action.Effect.WorkflowURL == receipt.URL
	}

	if receipt.Effect == operation.EffectComment {
		if action.Effect == nil || action.Effect.IssueNumber != receipt.Number {
			return false
		}

		target := "issues"
		if action.Effect.IssueKind == "pull-request" {
			target = "pull"
		}

		return receipt.URL == fmt.Sprintf("https://github.com/%s/%s/%d", action.Repository, target, receipt.Number)
	}

	return action.Review != nil && receipt.Effect == operation.EffectPullRequest
}

func (r *reduction) projectOperatorEvent(event operation.Envelope) {
	if event.Intent == nil {
		return
	}

	index := r.actionIndex(event.Intent.SubjectID)
	if index < 0 {
		return
	}

	action := &r.state.Dashboard.PendingActions[index]

	if event.Kind == operation.KindDecision {
		switch event.Outcome {
		case operation.OutcomeApproved:
			action.State = databranch.ActionApproved
		case operation.OutcomeRejected:
			action.State = databranch.ActionRejected
		case operation.OutcomeRevisionRequested:
			action.State = databranch.ActionRevisionRequested
		default:
			return
		}

		action.RequestID = event.RequestID
		action.SubmittedAt = event.OccurredAt

		return
	}

	if event.Kind != operation.KindApply || action.RequestID != event.RequestID {
		return
	}

	switch event.Outcome {
	case operation.OutcomeCompleted, operation.OutcomeAlreadyApplied, operation.OutcomePolicyRefused:
		action.State = databranch.ActionAcknowledged
	case operation.OutcomeStaleBinding, operation.OutcomeExpired:
		action.State = databranch.ActionInvalidated
	case operation.OutcomeSkippedNoWriteCredential:
		action.State = databranch.ActionPending
		if event.Run != nil {
			r.deferReview(*event.Run, action.ID)
		}
	}
}

// reserveOperatorChild publishes the next operation in the same commit as the
// accepted decision. A retry sees the same destination before it dispatches.
func (r *reduction) reserveOperatorChild(event operation.Envelope) error {
	if event.Kind != operation.KindDecision || event.Intent == nil || !event.Intent.Authorizes(event.Outcome) {
		return nil
	}

	child := databranch.Operation{
		Subject: event.Subject, Lineage: event.Lineage, CreatedAt: event.OccurredAt, UpdatedAt: event.OccurredAt,
		RequestID: event.RequestID, Status: operation.StatusPending, Phases: []databranch.Phase{},
	}

	var err error

	switch event.Outcome {
	case operation.OutcomeApproved:
		child.Kind = operation.KindApply
		child.ID, err = operation.IDForRequest(child.Kind, event.RequestID)

		child.Intent = event.Intent
		if event.Run != nil {
			child.Phases = append(child.Phases, databranch.Phase{
				Name: "apply", Job: event.Run.Workflow, Status: databranch.PhaseQueued, Run: *event.Run,
			})
		}
	case operation.OutcomeRevisionRequested, operation.OutcomeRetryRequested:
		child.Kind = operation.KindRepair
		child.ID, err = operation.RepairIDForRequest(event.Intent.Action, event.RequestID)
		child.Subject.ActionID = ""
		child.Subject.ProposalID = ""

		child.Budget = &databranch.RepairBudget{MaxIterations: operation.MaxRepairIterations}
		if event.Intent.Action == operation.ActionRevise {
			parent := r.state.Operations[child.Lineage.ParentOperationID].Operation

			child.Budget.UsedIterations = len(parent.Attempts)
			if parent.Budget != nil {
				child.Budget.UsedIterations = parent.Budget.UsedIterations
			}
		}
	default:
		return nil
	}

	if err != nil {
		return err
	}

	if _, exists := r.state.Operations[child.ID]; exists {
		return fmt.Errorf("%w: operator child operation %s already exists", ErrBindingConflict, child.ID)
	}

	if event.Run != nil {
		child.Owner = directOwner(*event.Run)
		if child.Kind == operation.KindRepair {
			child.RepairObservation = currentRepairObservation(r.state.Dashboard, child.Subject)
		}
	}

	record := databranch.OperationRecord{SchemaVersion: databranch.RecordSchemaVersion, Operation: child, Events: []databranch.EventReference{}}
	r.state.Operations[child.ID] = record
	r.storeOperationProjection(child)

	return putRecord(r.changes, databranch.OperationPath(child.ID), record)
}
