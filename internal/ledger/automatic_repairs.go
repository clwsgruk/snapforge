package ledger

import (
	"slices"
	"time"

	"github.com/clwsgruk/snapforge/internal/observation"

	"github.com/clwsgruk/snapforge/internal/operation"
	"github.com/clwsgruk/snapforge/internal/snapshot"
)

// reserveScannedRepairs records an initial repair in the same tree as its
// exact coverage and classification. A delayed older scan cannot authorize
// new work after the latest scan has advanced.
func (r *reduction) reserveScannedRepairs(coverage ScanCoverageAttempt, result operation.RepositoryScan) error {
	dashboard := &r.state.Dashboard
	if current := dashboard.LastScan; current != nil && coverage.OccurredAt.Before(current.CompletedAt) {
		return nil
	}

	for _, finding := range result.Findings {
		if _, ok := snapshot.CurrentSourceDefect(finding, result.Classifications); !ok {
			continue
		}

		if err := r.reserveRepair(finding, coverage.OccurredAt); err != nil {
			return err
		}
	}

	return nil
}

func (r *reduction) reserveRepair(finding observation.Finding, when time.Time) error {
	id := operation.AutomaticRepairID(finding.Repository, finding.ID)
	if _, exists := r.state.Operations[id]; exists || slices.ContainsFunc(r.state.Dashboard.Operations, func(existing snapshot.Operation) bool {
		return existing.ID == id
	}) {
		return nil
	}

	child := snapshot.Operation{
		ID: id, Kind: operation.KindRepair, Status: operation.StatusPending,
		Subject:   operation.Subject{Repository: finding.Repository, FindingID: finding.ID},
		CreatedAt: when, UpdatedAt: when,
		Budget: &snapshot.RepairBudget{MaxIterations: operation.MaxRepairIterations},
		Phases: []snapshot.Phase{},
	}
	record := OperationRecord{SchemaVersion: RecordSchemaVersion, Operation: child, Events: []EventReference{}}
	r.state.Operations[id] = record
	r.storeOperationProjection(child)

	return putRecord(r.changes, operationPath(id), record)
}
