package operation

import (
	"errors"
	"fmt"
	"strings"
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
	return e.Kind != KindSweep && e.RecordedBy != nil && e.RecordedBy.Workflow == "sweep.yml"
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
	if !recoveredOutcome(outcome) {
		return Envelope{}, errInvalidRecoveredOutcome
	}

	if expected.RecordedBy == nil || expected.RecordedBy.Workflow != "sweep.yml" {
		return Envelope{}, fmt.Errorf("%w: recorded_by must identify a sweep", errInvalidRecoveredOutcome)
	}

	label := map[Outcome]string{
		OutcomeCancelled:   "Cancelled",
		OutcomeTimedOut:    "Timed out",
		OutcomeInterrupted: "Interrupted",
		OutcomeUnknown:     "Outcome unknown",
	}[outcome]
	runURL := fmt.Sprintf("https://github.com/%s/actions/runs/%d/attempts/%d", expected.Run.Repository, expected.Run.ID, expected.Run.Attempt)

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

	event := Envelope{
		SchemaVersion: SchemaVersion, EventID: "evt-recovered-" + strings.TrimPrefix(failureEventID(expected, outcome), "evt-"), OperationID: expected.OperationID,
		Kind: expected.Kind, Run: &run, RecordedBy: expected.RecordedBy, RepairIteration: iteration,
		Status: outcome.Status(), Outcome: outcome, Reason: Diagnostic(reason), OccurredAt: occurredAt,
		Subject: expected.Subject, OperatorRetryAllowed: expected.Kind == KindRepair && outcome.Retryable(), Lineage: expected.Lineage, RequestID: expected.RequestID,
	}
	if err := event.Validate(); err != nil {
		return Envelope{}, fmt.Errorf("validate recovered outcome: %w", err)
	}

	return event, nil
}
