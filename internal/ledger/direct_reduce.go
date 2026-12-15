package ledger

import (
	"fmt"

	"github.com/clwsgruk/snapforge/internal/databranch"

	"github.com/clwsgruk/snapforge/internal/operation"
)

func applyDirectResult(base State, handoff databranch.ResultHandoff, result directResult, pinInventory bool, options Options) (Change, databranch.ResultReceipt, error) {
	state, err := cloneState(base)
	if err != nil {
		return Change{}, databranch.ResultReceipt{}, err
	}

	event := result.event
	options = options.withDefaults()
	r := reduction{
		state: state, changes: make(map[string]Record), options: options, now: options.Now().UTC(),
		claims: []databranch.WorkItem{}, stagedCandidate: result.stagedCandidate,
	}

	r.producer = *event.Run
	if r.producer.Workflow == operation.MonitorWorkflow && !result.monitorCompleted {
		r.startMonitor(r.producer)
	}

	if err := r.verifyDirectClaim(handoff.Phase, event); err != nil {
		return Change{}, databranch.ResultReceipt{}, err
	}

	if event.Kind == operation.KindDecision {
		event, err = r.normalizeDirectDecision(event)
		if err != nil {
			return Change{}, databranch.ResultReceipt{}, err
		}
	}

	if err := r.processEvent(event); err != nil {
		return Change{}, databranch.ResultReceipt{}, err
	}

	if event.ScanResult != nil {
		if err := r.applyDirectScan(result, pinInventory); err != nil {
			return Change{}, databranch.ResultReceipt{}, err
		}
	}

	audit := r.state.Events[event.EventID]
	if audit.Accepted {
		if err := r.storeDirectEvidence(event, result.evidence); err != nil {
			return Change{}, databranch.ResultReceipt{}, err
		}
	}

	receipt := databranch.ResultReceipt{
		SchemaVersion: databranch.RecordSchemaVersion, Handoff: handoff, EventID: event.EventID, Outcome: audit.Entry.Outcome,
		Accepted: audit.Accepted, Classifications: databranch.Matrix{Include: r.claims},
	}
	if event.Kind == operation.KindDecision {
		r.bindDecisionChild(event, &receipt)
	}

	if err := putRecord(r.changes, handoff.ReceiptPath(), receipt); err != nil {
		return Change{}, databranch.ResultReceipt{}, err
	}

	change, err := r.finish()

	return change, receipt, err
}

func (r *reduction) verifyDirectClaim(phase databranch.ResultPhase, event operation.Envelope) error {
	switch phase {
	case databranch.PhaseClassify, databranch.PhaseEffect, databranch.PhaseRepair, databranch.PhaseStage:
		record, ok := r.state.Operations[event.OperationID]

		owner := record.Operation.Owner
		if !ok || !owner.Authorizes(*event.Run) || checkOperationBinding(record.Operation, event) != nil {
			return fmt.Errorf("%w: no current %s claim for this operation and run", ErrBindingConflict, phase)
		}

		if record.Operation.Intent != nil && (event.Intent == nil || *record.Operation.Intent != *event.Intent) {
			return fmt.Errorf("%w: intent differs from the reserved operation", ErrBindingConflict)
		}
	}

	return nil
}

func (r *reduction) bindDecisionChild(event operation.Envelope, receipt *databranch.ResultReceipt) {
	decision := r.state.Operations[event.OperationID].Operation

	receipt.Outcome = decision.Outcome
	if decision.Intent == nil || !decision.Intent.Authorizes(decision.Outcome) {
		return
	}

	var id string

	switch decision.Outcome {
	case operation.OutcomeApproved:
		id, _ = operation.IDForRequest(operation.KindApply, decision.RequestID)
	case operation.OutcomeRetryRequested, operation.OutcomeRevisionRequested:
		id, _ = operation.RepairIDForRequest(decision.Intent.Action, decision.RequestID)
	default:
		return
	}

	child, _ := r.state.projectedOperation(id)
	if child.Owner.Authorizes(*event.Run) && (!child.Status.Terminal() || child.ApplyNeedsReconciliation()) {
		receipt.ChildID = id
	}
}

func directOwner(run operation.Run) *operation.ClaimOwner {
	return &operation.ClaimOwner{Run: run, Ref: operation.ControllerRef}
}

func (r *reduction) checkDirectAutomaticEffect(record databranch.OperationRecord, event operation.Envelope) error {
	reservation := record.Operation
	if reservation.Intent == nil || !operation.AutomaticEffectAction(reservation.Intent.Action) ||
		event.Run.Workflow != "monitor.yaml" || event.Actor != operation.AutomaticRepairActor {
		return fmt.Errorf("%w: result does not name a monitor-owned automatic effect", ErrBindingConflict)
	}

	if event.Receipt != nil {
		index := r.actionIndex(reservation.Intent.SubjectID)
		if index < 0 || !receiptMatchesAction(*event.Receipt, r.state.Dashboard.PendingActions[index]) {
			return fmt.Errorf("%w: automatic effect receipt differs from the committed action", ErrBindingConflict)
		}
	}

	return nil
}

func (r *reduction) normalizeDirectDecision(event operation.Envelope) (operation.Envelope, error) {
	id, err := operation.IDForRequest(operation.KindDecision, event.RequestID)
	if err != nil || id != event.OperationID || event.Intent == nil {
		return event, fmt.Errorf("%w: decision has no independently validated request identity", ErrBindingConflict)
	}

	if existing, ok := r.state.Operations[id]; ok {
		return event, checkOperationBinding(existing.Operation, event)
	}

	if !event.Intent.Authorizes(event.Outcome) || r.checkOperatorEvent(event) == nil {
		return event, nil
	}

	event.Status = operation.StatusFailed
	event.Outcome = operation.OutcomeStaleBinding
	event.Reason = "The committed data head no longer authorizes this decision."

	return event, nil
}
