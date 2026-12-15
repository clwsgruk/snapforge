package ledger

import (
	"fmt"
	"slices"
	"time"

	"github.com/clwsgruk/snapforge/internal/databranch"
	"github.com/clwsgruk/snapforge/internal/operation"
)

// projectedOperation resolves read-only references to parents and existing
// claims. Transitions require the full event history in State.Operations.
func (s State) projectedOperation(id string) (databranch.Operation, bool) {
	for i := range s.Dashboard.Operations {
		if s.Dashboard.Operations[i].ID == id {
			return s.Dashboard.Operations[i], true
		}
	}

	return databranch.Operation{}, false
}

func (r *reduction) applyOperation(event operation.Envelope, digest string) (bool, bool, error) {
	terminalAlready := false
	replaceTerminal := false

	record, exists := r.state.Operations[event.OperationID]
	if exists {
		var err error

		record, err = cloneOperationRecord(record)
		if err != nil {
			return false, false, err
		}

		if err := checkOperationBinding(record.Operation, event); err != nil {
			return false, false, err
		}

		terminalAlready = record.Operation.Status.Terminal() || record.TerminalEventID != ""

		replaceTerminal = supersedesRecovery(record, event) || completesMeasurementRetry(record, event)
		if replaceTerminal {
			terminalAlready = false
		}

		if terminalAlready && event.ScanResult == nil {
			return false, true, nil
		}
	} else {
		if _, projected := r.state.projectedOperation(event.OperationID); projected {
			return false, false, fmt.Errorf("%w: missing record for projected operation %s", ErrBindingConflict, event.OperationID)
		}

		record = databranch.OperationRecord{
			SchemaVersion: databranch.RecordSchemaVersion,
			Operation: databranch.Operation{
				ID: event.OperationID, Kind: event.Kind, Subject: event.Subject, Lineage: event.Lineage,
				RequestID: event.RequestID, Intent: event.Intent, CreatedAt: event.OccurredAt, UpdatedAt: event.OccurredAt,
				Phases: []databranch.Phase{}, Attempts: []databranch.Attempt{}, Receipts: []operation.EffectReceipt{}, Evidence: []operation.EvidenceRef{},
			},
			Events: []databranch.EventReference{},
		}
	}

	projected := record.Operation

	advance := replaceTerminal || projected.UpdatedAt.IsZero() || !event.OccurredAt.Before(projected.UpdatedAt)
	if projected.CreatedAt.IsZero() || event.OccurredAt.Before(projected.CreatedAt) {
		projected.CreatedAt = event.OccurredAt
	}

	if event.OccurredAt.After(projected.UpdatedAt) {
		projected.UpdatedAt = event.OccurredAt
	}

	// Pending never regresses an admitted running operation. Other transitions
	// arrive ordered by occurrence and event ID within this reduction.
	if advance && (projected.Status != operation.StatusRunning || event.Status != operation.StatusPending) {
		projected.Status = event.Status
		projected.Outcome = event.Outcome
		projected.Reason = event.Reason
		projected.OperatorRetryAllowed = event.OperatorRetryAllowed
	}

	if advance && event.Status.Terminal() {
		record.TerminalEventID = event.EventID

		record.TerminalRecovery = nil
		if event.IsRecovered() {
			record.TerminalRecovery = event.Run
		}

		projected.CompletedAt = event.OccurredAt
	}

	// A dismissal becomes actionable when the publisher records it. An
	// already-running scan may have started after the decision worker ran.
	if advance && event.Kind == operation.KindDecision && event.Outcome == operation.OutcomeDismissed && r.now.After(projected.UpdatedAt) {
		projected.UpdatedAt = r.now
	}

	if event.Kind == operation.KindRepair {
		if projected.Budget == nil {
			projected.Budget = &databranch.RepairBudget{MaxIterations: operation.MaxRepairIterations}
		}

		projected.Budget.UsedIterations = max(projected.Budget.UsedIterations, event.RepairIteration)
		if advance && len(event.RepairAttempts) > 0 {
			r.publishRepairAttempts(&projected, event)
		} else if advance && !event.IsRecovered() {
			updateAttempt(&projected, event)
		}
	}

	if advance && event.Classification != nil {
		projected.ClassificationResult = event.Classification
	}

	if advance && event.Receipt != nil {
		projected.Receipts = append(projected.Receipts, *event.Receipt)
	}

	if advance && len(event.Evidence) > 0 {
		projected.Evidence = slices.Clone(event.Evidence)
	}

	updatePhase(&projected, event)

	switch event.Outcome {
	case operation.OutcomeSkippedNoWriteCredential:
		r.state.Dashboard.WritesEnabled = false
	case operation.OutcomeCompleted, operation.OutcomeAlreadyApplied:
		if event.Kind == operation.KindApply {
			r.state.Dashboard.WritesEnabled = true
		}
	}

	record.Events = append(record.Events, databranch.EventReference{
		EventID: event.EventID, PayloadDigest: digest, OccurredAt: event.OccurredAt,
		Status: event.Status, Outcome: event.Outcome,
	})
	record.Operation = projected
	r.state.Operations[event.OperationID] = record
	r.storeOperationProjection(projected)

	if err := putRecord(r.changes, databranch.OperationPath(event.OperationID), record); err != nil {
		return false, false, err
	}

	return true, false, nil
}

func supersedesRecovery(record databranch.OperationRecord, event operation.Envelope) bool {
	if record.TerminalRecovery == nil || !event.Status.Terminal() || event.IsRecovered() || event.Run == nil {
		return false
	}

	// A read-only reconciliation can confirm the original effect from a new
	// operator run. Its typed receipt passed the same durable reservation check.
	if event.Kind == operation.KindApply && event.Outcome == operation.OutcomeAlreadyApplied && event.Receipt != nil {
		return true
	}

	if record.Operation.Owner != nil {
		return sameWorkflowRun(*record.TerminalRecovery, *event.Run) && record.Operation.Owner.Owns(*event.Run)
	}

	return sameWorkflowRun(*record.TerminalRecovery, *event.Run) && event.Run.Attempt >= record.TerminalRecovery.Attempt
}

func completesMeasurementRetry(record databranch.OperationRecord, event operation.Envelope) bool {
	if event.Kind != operation.KindMeasure || event.Measure == nil || event.Outcome != operation.OutcomeCompleted ||
		event.Run == nil || !record.Operation.Status.Terminal() || record.Operation.Status == operation.StatusSucceeded {
		return false
	}

	var previousAttempt int

	for _, phase := range record.Operation.Phases {
		if sameWorkflowRun(phase.Run, *event.Run) {
			previousAttempt = max(previousAttempt, phase.Run.Attempt)
		}
	}

	return previousAttempt > 0 && event.Run.Attempt > previousAttempt
}

func checkOperationBinding(current databranch.Operation, event operation.Envelope) error {
	if !current.MatchesEvent(event) {
		return fmt.Errorf("%w: operation %s", ErrBindingConflict, event.OperationID)
	}

	return nil
}

func cloneOperationRecord(record databranch.OperationRecord) (databranch.OperationRecord, error) {
	encoded, err := databranch.EncodeRecord(record)
	if err != nil {
		return databranch.OperationRecord{}, err
	}

	cloned, err := databranch.DecodeOperationRecord(encoded)
	if err != nil {
		return databranch.OperationRecord{}, fmt.Errorf("clone operation %s: %w", record.Operation.ID, err)
	}

	return cloned, nil
}

func (r *reduction) storeOperationProjection(projected databranch.Operation) {
	for index, current := range r.state.Dashboard.Operations {
		if current.ID == projected.ID {
			r.state.Dashboard.Operations[index] = projected

			return
		}
	}

	r.state.Dashboard.Operations = append(r.state.Dashboard.Operations, projected)
}

func updatePhase(projected *databranch.Operation, event operation.Envelope) {
	if event.Run == nil {
		return
	}

	run := *event.Run
	status := PhaseForEvent(event)
	finished := completedAt(event)

	for index, phase := range projected.Phases {
		if phase.Run.Repository == run.Repository && phase.Run.ID == run.ID && phase.Run.Attempt == run.Attempt && phase.Job == run.Workflow && phase.Step == "" {
			projected.Phases[index].Status = status

			projected.Phases[index].CompletedAt = finished
			if projected.Phases[index].StartedAt.IsZero() {
				projected.Phases[index].StartedAt = event.OccurredAt
			}

			return
		}
	}

	projected.Phases = append(projected.Phases, databranch.Phase{
		Name: string(event.Kind), Job: run.Workflow, Status: status, Run: run,
		Iteration: event.RepairIteration, StartedAt: event.OccurredAt, CompletedAt: finished,
	})
}

// PhaseForEvent maps an envelope's lifecycle to its Actions phase conclusion.
func PhaseForEvent(event operation.Envelope) databranch.PhaseStatus {
	switch event.Status {
	case operation.StatusPending:
		return databranch.PhaseQueued
	case operation.StatusRunning:
		return databranch.PhaseInProgress
	case operation.StatusSucceeded:
		return databranch.PhaseSuccess
	case operation.StatusSkipped:
		return databranch.PhaseSkipped
	case operation.StatusCancelled:
		return databranch.PhaseCancelled
	default:
		return databranch.PhaseFailure
	}
}

func completedAt(event operation.Envelope) time.Time {
	if event.Status.Terminal() {
		return event.OccurredAt
	}

	return time.Time{}
}

func updateAttempt(projected *databranch.Operation, event operation.Envelope) {
	if event.RepairIteration == 0 {
		return
	}

	fillMissingAttempts(projected, event.RepairIteration, event.OccurredAt)

	attempt := &projected.Attempts[event.RepairIteration-1]
	if !attempt.CompletedAt.IsZero() && attempt.Status != databranch.AttemptRunning && attempt.Diagnostic != "attempt transition not retained" {
		return
	}

	attempt.Status = attemptStatus(event)
	attempt.StartedAt = firstNonZero(attempt.StartedAt, event.OccurredAt)
	attempt.CompletedAt = completedAt(event)
	attempt.Diagnostic = event.Reason
	attempt.Evidence = slices.Clone(event.Evidence)
}

func fillMissingAttempts(projected *databranch.Operation, count int, occurredAt time.Time) {
	for len(projected.Attempts) < count {
		iteration := len(projected.Attempts) + 1
		projected.Attempts = append(projected.Attempts, databranch.Attempt{
			Iteration: iteration, Status: databranch.AttemptError, Diagnostic: "attempt transition not retained",
			StartedAt: occurredAt, CompletedAt: occurredAt,
		})
	}
}

func attemptStatus(event operation.Envelope) databranch.AttemptStatus {
	if event.Status == operation.StatusRunning {
		return databranch.AttemptRunning
	}

	switch event.Outcome {
	case operation.OutcomeValidated:
		return databranch.AttemptValidated
	case operation.OutcomeNoChange:
		return databranch.AttemptNoChange
	case operation.OutcomeNoPatch:
		return databranch.AttemptNoPatch
	case operation.OutcomeValidationExhausted:
		return databranch.AttemptRejected
	default:
		return databranch.AttemptError
	}
}

func firstNonZero(values ...time.Time) time.Time {
	for _, value := range values {
		if !value.IsZero() {
			return value
		}
	}

	return time.Time{}
}
