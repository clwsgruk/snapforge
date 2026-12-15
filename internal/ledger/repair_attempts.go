package ledger

import (
	"slices"

	"github.com/clwsgruk/snapforge/internal/databranch"
	"github.com/clwsgruk/snapforge/internal/operation"
)

func (r *reduction) publishRepairAttempts(projected *databranch.Operation, event operation.Envelope) {
	first := event.RepairAttempts[0].Iteration
	if first > 1 && len(projected.Attempts) == 0 {
		// A revision consumes the predecessor's iteration budget. Reuse its
		// existing evidence and outcomes when those attempts are still known.
		parent, _ := r.state.projectedOperation(event.Lineage.ParentOperationID)
		if parent.Kind == operation.KindRepair && parent.Subject.Repository == event.Subject.Repository &&
			parent.Subject.FindingID == event.Subject.FindingID {
			projected.Attempts = slices.Clone(parent.Attempts[:min(len(parent.Attempts), first-1)])
			if len(projected.Attempts) > 0 {
				projected.Phases = append(slices.Clone(projected.Phases), parent.Phases...)
			}
		}
	}

	fillMissingAttempts(projected, event.RepairIteration, event.OccurredAt)

	for _, summary := range event.RepairAttempts {
		projected.Attempts[summary.Iteration-1] = projectRepairAttempt(summary, event)
	}
}

func projectRepairAttempt(summary operation.RepairAttemptSummary, event operation.Envelope) databranch.Attempt {
	status := databranch.AttemptError

	switch summary.Outcome {
	case operation.RepairAttemptOutcome(operation.OutcomeValidated):
		status = databranch.AttemptValidated
	case operation.RepairAttemptRejected:
		status = databranch.AttemptRejected
	case operation.RepairAttemptOutcome(operation.OutcomeNoChange):
		status = databranch.AttemptNoChange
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
		if ref.Kind == "repair-candidate" && status == databranch.AttemptValidated {
			attempt.Evidence = append(attempt.Evidence, ref)
		}
	}

	return attempt
}
