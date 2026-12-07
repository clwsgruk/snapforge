package ledger

import (
	"time"

	"github.com/clwsgruk/snapforge/internal/observation"

	"github.com/clwsgruk/snapforge/internal/databranch"
	"github.com/clwsgruk/snapforge/internal/operation"
)

// latestDismissals indexes the last signed decision for each finding. Repeated
// scans derive the same claim until an operator dismisses a later failure.
func (r *reduction) latestDismissals() map[operation.Subject]databranch.Operation {
	latest := make(map[operation.Subject]databranch.Operation)

	for _, record := range r.state.Operations {
		decision := record.Operation
		if decision.Kind != operation.KindDecision || decision.Outcome != operation.OutcomeDismissed {
			continue
		}

		subject := operation.Subject{Repository: decision.Subject.Repository, FindingID: decision.Subject.FindingID}
		previous := latest[subject]

		order := decision.UpdatedAt.Compare(previous.UpdatedAt)
		if order > 0 || (order == 0 && decision.ID > previous.ID) {
			latest[subject] = decision
		}
	}

	return latest
}

func (r *reduction) reserveRepairClaim(finding observation.Finding, id, predecessor string, when time.Time, owner *operation.ClaimOwner) (databranch.Operation, error) {
	child := databranch.Operation{
		ID: id, Kind: operation.KindRepair, Status: operation.StatusPending,
		Subject:   operation.Subject{Repository: finding.Repository, FindingID: finding.ID},
		CreatedAt: when, UpdatedAt: when, Lineage: operation.Lineage{RetryOf: predecessor},
		Budget: &databranch.RepairBudget{MaxIterations: operation.MaxRepairIterations},
		Phases: []databranch.Phase{}, Owner: owner,
	}
	child.RepairObservation = currentRepairObservation(r.state.Dashboard, child.Subject)

	return child, r.storeClaim(child)
}

func currentRepairObservation(dashboard databranch.Dashboard, subject operation.Subject) *databranch.RepairObservation {
	for _, finding := range dashboard.Findings {
		if finding.ID != subject.FindingID || finding.Repository != subject.Repository {
			continue
		}

		classification, ok := databranch.CurrentSourceDefect(finding, dashboard.Classifications)
		if ok {
			return &databranch.RepairObservation{
				ObservationRef: finding.ObservationRef, ObservedAt: finding.LastSeenAt, ClassificationID: classification.ID,
			}
		}
	}

	return nil
}
