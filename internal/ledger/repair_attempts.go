package ledger

import (
	"slices"
	"time"

	"github.com/clwsgruk/snapforge/internal/databranch"
	"github.com/clwsgruk/snapforge/internal/operation"
)

// RepairStatsRecord retains model usage and outcomes for an accepted worker
// result independently of the expiring Actions artifacts.
type RepairStatsRecord struct {
	SchemaVersion string               `json:"schema_version"`
	EventID       string               `json:"event_id"`
	OperationID   string               `json:"operation_id"`
	Run           operation.Run        `json:"run"`
	OccurredAt    time.Time            `json:"occurred_at"`
	Attempts      []RepairAttemptStats `json:"attempts"`
}

// RepairAttemptStats contains durable usage and an identity for one iteration.
type RepairAttemptStats struct {
	Iteration   int                            `json:"iteration"`
	CompletedAt time.Time                      `json:"completed_at"`
	Outcome     operation.RepairAttemptOutcome `json:"outcome"`
	Agent       operation.RepairAgentStats     `json:"agent"`
}

func (r *reduction) publishRepairAttempts(projected *databranch.Operation, event operation.Envelope) error {
	first := event.RepairAttempts[0].Iteration
	if first > 1 && len(projected.Attempts) == 0 {
		// A revision consumes the predecessor's iteration budget. Reuse its
		// existing evidence and outcomes when those attempts are still known.
		parent := r.state.Operations[event.Lineage.ParentOperationID].Operation
		if parent.Kind == operation.KindRepair && parent.Subject.Repository == event.Subject.Repository &&
			parent.Subject.FindingID == event.Subject.FindingID {
			projected.Attempts = slices.Clone(parent.Attempts[:min(len(parent.Attempts), first-1)])
			if len(projected.Attempts) > 0 {
				projected.Phases = append(slices.Clone(projected.Phases), parent.Phases...)
			}
		}
	}

	fillMissingAttempts(projected, event.RepairIteration, event.OccurredAt)

	stats := RepairStatsRecord{
		SchemaVersion: RecordSchemaVersion, EventID: event.EventID, OperationID: event.OperationID, Run: *event.Run,
		OccurredAt: event.OccurredAt, Attempts: make([]RepairAttemptStats, 0, len(event.RepairAttempts)),
	}

	for _, summary := range event.RepairAttempts {
		projected.Attempts[summary.Iteration-1] = projectRepairAttempt(summary, event)
		stats.Attempts = append(stats.Attempts, RepairAttemptStats{
			Iteration: summary.Iteration, CompletedAt: summary.CompletedAt, Outcome: summary.Outcome, Agent: summary.Agent,
		})
	}

	return putRecord(r.changes, statsPath(event), stats)
}

func projectRepairAttempt(summary operation.RepairAttemptSummary, event operation.Envelope) databranch.Attempt {
	status := databranch.AttemptError

	switch summary.Outcome {
	case operation.RepairAttemptOutcome(operation.OutcomeValidated):
		status = databranch.AttemptValidated
	case operation.RepairAttemptRejected:
		status = databranch.AttemptRejected
	case operation.RepairAttemptOutcome(operation.OutcomeNoPatch):
		status = databranch.AttemptNoPatch
	}

	attempt := databranch.Attempt{
		Iteration: summary.Iteration, Status: status, PatchDigest: summary.PatchDigest,
		Usage: databranch.Usage(summary.Agent), StartedAt: summary.StartedAt, CompletedAt: summary.CompletedAt,
	}

	for _, check := range summary.Validators {
		attempt.Validations = append(attempt.Validations, databranch.Validation{Name: check.Name, Status: check.Status})
		if attempt.FailedValidator == "" && (check.Status == "failed" || check.Status == "unavailable") {
			attempt.FailedValidator = check.Name
			attempt.Diagnostic = check.Diagnostic
		}
	}

	if attempt.Diagnostic == "" && summary.Iteration == event.RepairIteration {
		attempt.Diagnostic = event.Reason
	}

	for _, ref := range event.Evidence {
		if ref.Kind == "repair-attempts" || (ref.Kind == "repair-candidate" && status == databranch.AttemptValidated) {
			attempt.Evidence = append(attempt.Evidence, ref)
		}
	}

	return attempt
}
