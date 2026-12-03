package ledger

import (
	"fmt"

	"github.com/clwsgruk/snapforge/internal/databranch"
	"github.com/clwsgruk/snapforge/internal/operation"
)

func (r *reduction) reserveScannedEffects(event operation.Envelope) error {
	dashboard := &r.state.Dashboard

	scan := dashboard.LastScan
	if scan == nil || event.Run == nil || event.OperationID != scan.OperationID ||
		event.Run.Repository != scan.Run.Repository || event.Run.Workflow != scan.Run.Workflow || event.Run.ID != scan.Run.ID {
		return nil
	}

	return r.reserveCurrentEffects(operation.Subject{})
}

func (r *reduction) reserveCurrentEffects(subject operation.Subject) error {
	dashboard := &r.state.Dashboard
	scan := dashboard.LastScan

	if scan == nil {
		return nil
	}

	for index, action := range dashboard.PendingActions {
		verb := operation.Action(action.Kind)
		if (subject.FindingID != "" && (action.FindingID != subject.FindingID || action.Repository != subject.Repository)) ||
			!operation.AutomaticEffectAction(verb) || action.State != databranch.ActionPending ||
			!databranch.AutomaticEffectCurrent(*dashboard, action) {
			continue
		}

		if _, err := r.reserveEffect(index, scan, nil); err != nil {
			return err
		}
	}

	return nil
}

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

func (r *reduction) checkAutomaticEffect(event operation.Envelope) error {
	record, found := r.state.Operations[event.OperationID]

	if r.direct && found && record.Operation.Owner != nil {
		return r.checkDirectAutomaticEffect(record, event)
	}

	reservation := record.Operation
	if !found || reservation.Kind != operation.KindApply || event.Kind != operation.KindApply ||
		reservation.Intent == nil || !operation.AutomaticEffectAction(reservation.Intent.Action) ||
		event.Run == nil || event.Run.Workflow != operation.AutomaticEffectWorkflow {
		return fmt.Errorf("%w: automatic effect has no published scan reservation", ErrBindingConflict)
	}

	if err := checkOperationBinding(reservation, event); err != nil {
		return err
	}

	var registered, exact, admitted bool

	for _, phase := range reservation.Phases {
		if phase.Run.Workflow != operation.AutomaticEffectWorkflow {
			continue
		}

		registered = true

		if sameRun(phase.Run, *event.Run) {
			exact = true
			admitted = admitted || phase.Status == databranch.PhaseInProgress
		}
	}

	if event.IsRecovered() {
		if !admitted && (!reservation.Status.Terminal() || !exact) {
			return fmt.Errorf("%w: recovery must match the admitted effect attempt", ErrBindingConflict)
		}

		return nil
	}

	if event.Intent == nil || event.Actor != operation.AutomaticRepairActor {
		return fmt.Errorf("%w: automatic result is missing the Actions bot intent", ErrBindingConflict)
	}

	if event.Status == operation.StatusRunning {
		_, current := databranch.AutomaticEffectFor(r.state.Dashboard, reservation, false)
		if registered || reservation.Status != operation.StatusPending || !current {
			return fmt.Errorf("%w: automatic effect is not eligible for admission", ErrBindingConflict)
		}

		return nil
	}

	if !event.Status.Terminal() || !automaticEffectOutcome(event.Outcome) || !registered || (!exact && event.Outcome != operation.OutcomeAlreadyApplied) {
		return fmt.Errorf("%w: automatic effect result has no matching admission", ErrBindingConflict)
	}

	action, ok := databranch.AutomaticEffectFor(r.state.Dashboard, reservation, true)
	if !ok && !reservation.Status.Terminal() {
		return fmt.Errorf("%w: automatic effect lost its bound action", ErrBindingConflict)
	}

	if event.Receipt != nil && (!ok || !receiptMatchesAction(*event.Receipt, action)) &&
		(!reservation.Status.Terminal() || supersedesRecovery(record, event)) {
		return fmt.Errorf("%w: automatic effect receipt differs from its reservation", ErrBindingConflict)
	}

	return nil
}

func automaticEffectOutcome(outcome operation.Outcome) bool {
	switch outcome {
	case operation.OutcomeCompleted, operation.OutcomeAlreadyApplied, operation.OutcomePolicyRefused,
		operation.OutcomeStaleBinding, operation.OutcomeExpired, operation.OutcomeSkippedNoWriteCredential:
		return true
	default:
		return false
	}
}
