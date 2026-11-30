package collection

import (
	"fmt"
	"slices"
	"time"

	"github.com/clwsgruk/snapforge/internal/operation"
)

// BuildCoverageEnvelope creates reconcile's terminal event for a scan. Batch
// envelopes remain running events; only this envelope completes or fails the operation.
func BuildCoverageEnvelope(reconciliation Reconciliation, run operation.Run, occurredAt time.Time) (operation.Envelope, error) {
	scanID := reconciliation.Coverage.ScanID
	if scanID != operation.ScanIDForRun(run.ID) || run.Workflow != "monitor.yml" {
		return operation.Envelope{}, fmt.Errorf("%w: coverage does not match reconcile run", ErrInvalidManifest)
	}

	occurredAt = occurredAt.UTC().Truncate(time.Second)
	if reconciliation.Status == CoverageWorkerError {
		envelope := operation.FailureRecord(operation.Expected{
			OperationID: scanEnvelopeOperationID(scanID),
			Kind:        operation.KindScan,
			Run:         run,
			StepOutcome: operation.StepFailure,
			OccurredAt:  occurredAt,
		}, ErrInvalidManifest)
		if err := envelope.Validate(); err != nil {
			return operation.Envelope{}, fmt.Errorf("validate reconcile worker error: %w", err)
		}

		return envelope, nil
	}

	scan := operation.Scan{
		ID: scanID,
		Inventory: operation.ScanInventory{
			Source:    reconciliation.Coverage.Inventory.URL,
			Digest:    reconciliation.Coverage.Inventory.Digest,
			FetchedAt: reconciliation.Coverage.Inventory.FetchedAt,
		},
		ExpectedRepositories: slices.Clone(reconciliation.Coverage.ExpectedRepositories),
		Batches:              []operation.ScanBatch{},
	}

	for _, batch := range reconciliation.Coverage.Batches {
		scan.Batches = append(scan.Batches, operation.ScanBatch{
			ID:                   batch.ID,
			RunAttempt:           batch.RunAttempt,
			ResultDigest:         batch.ResultDigest,
			ExpectedRepositories: slices.Clone(batch.ExpectedRepositories),
			ReturnedRepositories: slices.Clone(batch.ReturnedRepositories),
			CompleteRepositories: slices.Clone(batch.CompleteRepositories),
		})
	}

	var outcome operation.Outcome

	switch reconciliation.Status {
	case CoverageComplete:
		outcome = operation.OutcomeCompleted
	case CoverageIncomplete:
		outcome = operation.OutcomeScanIncomplete
	case CoverageInventoryUnavailable:
		outcome = operation.OutcomeInventoryUnavailable
	default:
		return operation.Envelope{}, fmt.Errorf("%w: unknown coverage status %q", ErrInvalidManifest, reconciliation.Status)
	}

	runCopy := run

	envelope := operation.Envelope{
		SchemaVersion:        operation.SchemaVersion,
		EventID:              scanEventID(scanEnvelopeOperationID(scanID), run),
		OperationID:          scanEnvelopeOperationID(scanID),
		Kind:                 operation.KindScan,
		Run:                  &runCopy,
		Status:               outcome.Status(),
		Outcome:              outcome,
		Reason:               redactedDiagnostic(reconciliation.Reason),
		OccurredAt:           occurredAt,
		OperatorRetryAllowed: outcome.Retryable(),
		Scan:                 &scan,
	}
	if err := envelope.Validate(); err != nil {
		return operation.Envelope{}, fmt.Errorf("validate coverage envelope: %w", err)
	}

	return envelope, nil
}
