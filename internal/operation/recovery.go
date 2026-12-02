package operation

import (
	"errors"
	"fmt"
	"strings"
)

const (
	// MaintenanceWorkflow records protected recovery and weekly measurements.
	MaintenanceWorkflow = "maintenance.yml"
	// RecoveryClassify identifies the classifier job of an owned operation.
	RecoveryClassify = "classify"
	// RecoveryEffect identifies the target effect job of an owned operation.
	RecoveryEffect = "effect"
	// RecoveryRepair identifies the repair/validation job of an owned operation.
	RecoveryRepair = "repair"
	// RecoveryStage identifies the staging job of an already validated repair.
	RecoveryStage = "stage"
)

var errInvalidRecoveredOutcome = errors.New("recovered outcome must be cancelled, timed out, interrupted or outcome-unknown")

// RecoveryOutcome maps the terminal conclusion of an Actions attempt to the
// fallback outcome recorded when its worker result is missing.
func RecoveryOutcome(conclusion string) Outcome {
	switch conclusion {
	case "cancelled":
		return OutcomeCancelled
	case "timed_out":
		return OutcomeTimedOut
	case "failure", "startup_failure", "stale":
		return OutcomeInterrupted
	default:
		return OutcomeUnknown
	}
}

// IsRecovered identifies a transition recorded by a sweep on behalf of
// another workflow. Both attempts still require independent verification.
func (e Envelope) IsRecovered() bool {
	return e.Kind != KindSweep && e.RecordedBy != nil && (e.RecordedBy.Workflow == "sweep.yml" || e.RecordedBy.Workflow == MaintenanceWorkflow)
}

func recoveredOutcome(outcome Outcome) bool {
	switch outcome {
	case OutcomeCancelled, OutcomeTimedOut, OutcomeInterrupted, OutcomeUnknown:
		return true
	default:
		return false
	}
}

// RecoveredRecord synthesizes a terminal outcome for an outstanding operation
// after a sweep has inspected its original Actions attempt. The recording sweep
// is mandatory and the original run remains in Run, so the durable audit and
// dashboard phase link to the worker whose outcome was recovered. Event IDs are
// deterministic for an operation, original attempt, repair budget and outcome.
func RecoveredRecord(expected Expected, outcome Outcome, detail string) (Envelope, error) {
	return recoveredRecord(expected, outcome, "", detail)
}

// RecoverClaim builds a provisional result from an inspected owned job.
func RecoverClaim(expected Expected, outcome Outcome, phase, detail string) (Envelope, error) {
	return recoveredRecord(expected, outcome, phase, detail)
}

func recoveredRecord(expected Expected, outcome Outcome, phase, detail string) (Envelope, error) {
	if !recoveredOutcome(outcome) {
		return Envelope{}, errInvalidRecoveredOutcome
	}

	if expected.RecordedBy == nil || (expected.RecordedBy.Workflow != "sweep.yml" && expected.RecordedBy.Workflow != MaintenanceWorkflow) {
		return Envelope{}, fmt.Errorf("%w: recorded_by must identify a sweep", errInvalidRecoveredOutcome)
	}

	label := map[Outcome]string{
		OutcomeCancelled:   "Cancelled",
		OutcomeTimedOut:    "Timed out",
		OutcomeInterrupted: "Interrupted",
		OutcomeUnknown:     "Outcome unknown",
	}[outcome]
	runURL := fmt.Sprintf("https://github.com/%s/actions/runs/%d/attempts/%d", expected.Run.Repository, expected.Run.ID, expected.Run.Attempt)

	if expected.Run.JobID > 0 {
		runURL = fmt.Sprintf("https://github.com/%s/actions/runs/%d/job/%d", expected.Run.Repository, expected.Run.ID, expected.Run.JobID)
	}

	reason := label + ": " + strings.TrimSpace(detail) + "; run " + runURL
	if strings.TrimSpace(detail) == "" {
		reason = label + ": no terminal outcome was committed; run " + runURL
	}

	occurredAt := expected.OccurredAt.UTC()
	if occurredAt.IsZero() {
		return Envelope{}, fmt.Errorf("%w: original attempt needs a timestamp", errInvalidRecoveredOutcome)
	}

	iteration := 0
	if expected.Kind == KindRepair {
		iteration = min(max(expected.RepairIteration, 0), MaxRepairIterations)
	}

	run := expected.Run

	eventID := "evt-recovered-" + strings.TrimPrefix(failureEventID(expected, outcome), "evt-")
	if phase != "" {
		eventID += "-" + phase
	}

	event := Envelope{
		SchemaVersion: SchemaVersion, EventID: eventID, OperationID: expected.OperationID, RecoveryPhase: phase,
		Kind: expected.Kind, Run: &run, RecordedBy: expected.RecordedBy, RepairIteration: iteration,
		Status: outcome.Status(), Outcome: outcome, Reason: Diagnostic(reason), OccurredAt: occurredAt,
		Subject: expected.Subject, OperatorRetryAllowed: expected.Kind == KindRepair && phase != RecoveryStage && outcome.Retryable(), Lineage: expected.Lineage, RequestID: expected.RequestID,
	}
	if err := event.Validate(); err != nil {
		return Envelope{}, fmt.Errorf("validate recovered outcome: %w", err)
	}

	return event, nil
}

func (e Envelope) validateRecoveryPhase(p *problems) {
	if e.RecordedBy == nil || e.RecordedBy.Workflow != MaintenanceWorkflow {
		p.check(e.RecoveryPhase == "", "recovery_phase requires protected maintenance")

		return
	}

	valid := (e.Kind == KindClassify && e.RecoveryPhase == RecoveryClassify) ||
		(e.Kind == KindApply && e.RecoveryPhase == RecoveryEffect) ||
		(e.Kind == KindRepair && (e.RecoveryPhase == RecoveryRepair || e.RecoveryPhase == RecoveryStage))
	p.check(valid, "maintenance must identify a phase of a recoverable claim")
}
