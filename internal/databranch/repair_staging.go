package databranch

import (
	"slices"

	"github.com/clwsgruk/snapforge/internal/operation"
)

// RepairStagingEvidence checks that the stage names the accepted validation
// terminal and exact candidate on the same repair operation and workflow run.
func RepairStagingEvidence(record OperationRecord, event operation.Envelope) (operation.EvidenceRef, bool) {
	stage, run := event.Staging, event.Run

	repair := record.Operation
	if stage == nil || run == nil || record.TerminalEventID != stage.ValidationEventID ||
		repair.Kind != operation.KindRepair || repair.Outcome != operation.OutcomeValidated ||
		!repair.MatchesEvent(event) || repair.Budget == nil || repair.Budget.UsedIterations != event.RepairIteration {
		return operation.EvidenceRef{}, false
	}

	if !slices.ContainsFunc(repair.Phases, func(phase Phase) bool {
		return phase.Step != "staging" && phase.Run.ID == run.ID && phase.Run.Repository == run.Repository && phase.Run.Workflow == run.Workflow && phase.Run.Attempt == stage.ValidationAttempt
	}) {
		return operation.EvidenceRef{}, false
	}

	for _, evidence := range repair.Evidence {
		if evidence.Kind == "repair-candidate" && evidence.RunID == run.ID &&
			evidence.RunAttempt == stage.ValidationAttempt && evidence.Digest == stage.CandidateDigest {
			return evidence, true
		}
	}

	return operation.EvidenceRef{}, false
}
