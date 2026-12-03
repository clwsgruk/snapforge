package ledger

import (
	"fmt"
	"slices"
	"strings"
	"time"

	"github.com/clwsgruk/snapforge/internal/databranch"
	"github.com/clwsgruk/snapforge/internal/operation"
)

// BatchRetention is how long reconcile waits for a referenced staged result.
const BatchRetention = 60 * 24 * time.Hour

type referenceResult int

const (
	referenceApplied referenceResult = iota
	referenceAwaiting
	referenceExpired
)

func (r *reduction) applyScan(event operation.Envelope, digest string) error {
	scan := *event.Scan
	if err := r.checkScanDigest(scan.ID, scan.Inventory.Digest); err != nil {
		return err
	}

	attempt := ScanCoverageAttempt{
		EventID: event.EventID, PayloadDigest: digest, OperationID: event.OperationID, Run: *event.Run,
		Status: event.Status, Outcome: event.Outcome, Reason: event.Reason, OccurredAt: event.OccurredAt, Scan: scan,
	}
	record := r.state.Scans[scan.ID]
	record.SchemaVersion = databranch.RecordSchemaVersion
	record.ScanID = scan.ID

	record.InventoryDigest = scan.Inventory.Digest
	if len(record.Attempts) > 0 {
		if record.Attempts[0].OperationID != event.OperationID {
			return fmt.Errorf("%w: scan %s operation changed", ErrBindingConflict, scan.ID)
		}

		if err := checkCoverageBinding(record.Attempts[0].Scan, scan); err != nil {
			return err
		}

		record.Attempts = slices.Clone(record.Attempts)
	}

	record.Attempts = append(record.Attempts, attempt)
	r.state.Scans[scan.ID] = record

	if err := putRecord(r.changes, scanPath(scan.ID), record); err != nil {
		return err
	}

	pending, expired := []string{}, []string{}

	for _, batch := range scan.Batches {
		result, err := r.applyCoverageReference(attempt, batch)
		if err != nil {
			return err
		}

		switch result {
		case referenceAwaiting:
			pending = append(pending, batch.ID)
		case referenceExpired:
			expired = append(expired, batch.ID)
		}
	}

	if r.updateLastScan(attempt, pending, expired) {
		if len(scan.ExpectedRepositories) > 0 {
			r.state.Dashboard.Observations.Repositories = unionStrings(r.state.Dashboard.Observations.Repositories, scan.ExpectedRepositories)
		}

		if scan.Inventory.Source != "" {
			r.state.Dashboard.Observations.RepositorySource = scan.Inventory.Source
		}

		r.markIncompleteCoverage(scan)
	}

	return nil
}

func (r *reduction) applyScanBatch(event operation.Envelope, digest string) error {
	batch := *event.ScanBatch
	if err := r.checkScanDigest(batch.ScanID, batch.InventoryDigest); err != nil {
		return err
	}

	if err := r.checkBatchBindings(batch); err != nil {
		return err
	}

	attempt := ScanBatchAttempt{
		EventID: event.EventID, PayloadDigest: digest, OperationID: event.OperationID, Run: *event.Run,
		OccurredAt: event.OccurredAt, Result: batch,
	}
	key := scanBatchKey(batch.ScanID, batch.BatchID)
	record := r.state.ScanBatches[key]
	record.SchemaVersion = databranch.RecordSchemaVersion
	record.ScanID = batch.ScanID
	record.BatchID = batch.BatchID

	record.InventoryDigest = batch.InventoryDigest
	if len(record.Attempts) > 0 {
		first := record.Attempts[0]
		if first.OperationID != event.OperationID {
			return fmt.Errorf("%w: batch %s/%s operation changed", ErrBindingConflict, batch.ScanID, batch.BatchID)
		}

		if !slices.Equal(first.Result.ExpectedRepositories, batch.ExpectedRepositories) {
			return fmt.Errorf("%w: batch %s/%s expected repositories", ErrBindingConflict, batch.ScanID, batch.BatchID)
		}

		for _, previous := range record.Attempts {
			if previous.Result.RunAttempt == batch.RunAttempt {
				return fmt.Errorf("%w: batch %s/%s attempt %d has two events", ErrEventConflict, batch.ScanID, batch.BatchID, batch.RunAttempt)
			}
		}

		record.Attempts = slices.Clone(record.Attempts)
	}

	record.Attempts = append(record.Attempts, attempt)
	r.state.ScanBatches[key] = record

	if err := putRecord(r.changes, scanBatchPath(batch.ScanID, batch.BatchID), record); err != nil {
		return err
	}

	if err := r.writeScanBatchIndex(batch.ScanID); err != nil {
		return err
	}

	// Staging alone has no projection effect. Only an existing exact coverage
	// reference can apply this result, including coverage retained from an
	// earlier publisher run.
	coverage := r.state.Scans[batch.ScanID]
	for _, coverageAttempt := range coverage.Attempts {
		for _, reference := range coverageAttempt.Scan.Batches {
			if reference.ID != batch.BatchID || reference.RunAttempt != batch.RunAttempt {
				continue
			}

			if _, err := r.applyCoverageReference(coverageAttempt, reference); err != nil {
				return err
			}
		}
	}

	if len(coverage.Attempts) > 0 {
		latest := coverage.Attempts[0]
		for _, candidate := range coverage.Attempts[1:] {
			if candidate.OccurredAt.After(latest.OccurredAt) {
				latest = candidate
			}
		}

		pending, expired := []string{}, []string{}

		for _, reference := range latest.Scan.Batches {
			result, err := r.applyCoverageReference(latest, reference)
			if err != nil {
				return err
			}

			switch result {
			case referenceAwaiting:
				pending = append(pending, reference.ID)
			case referenceExpired:
				expired = append(expired, reference.ID)
			}
		}

		r.updateLastScan(latest, pending, expired)
	}

	return nil
}

// applyCoverageReference applies exactly one staged result. A missing record
// is awaiting until the retention deadline; a mismatched binding is rejected.
func (r *reduction) applyCoverageReference(coverage ScanCoverageAttempt, reference operation.ScanBatch) (referenceResult, error) {
	if len(reference.ReturnedRepositories) == 0 {
		return referenceApplied, nil // No result was staged; prior state is retained.
	}

	record, ok := r.state.ScanBatches[scanBatchKey(coverage.Scan.ID, reference.ID)]
	if !ok {
		return r.missingReference(coverage), nil
	}

	for _, staged := range record.Attempts {
		if staged.Result.RunAttempt != reference.RunAttempt {
			continue
		}

		if !r.now.Before(coverage.OccurredAt.Add(BatchRetention)) {
			return referenceExpired, nil
		}

		resultDigest, err := staged.Result.Digest()
		if err != nil {
			return referenceApplied, err
		}

		if resultDigest != reference.ResultDigest {
			return referenceApplied, fmt.Errorf("%w: batch %s/%s attempt %d result digest", ErrEventConflict, coverage.Scan.ID, reference.ID, reference.RunAttempt)
		}

		if staged.OperationID != coverage.OperationID || !sameMonitorRun(staged.Run, coverage.Run) {
			return referenceApplied, fmt.Errorf("%w: batch %s/%s operation or monitor run", ErrBindingConflict, coverage.Scan.ID, reference.ID)
		}

		if staged.Result.InventoryDigest != coverage.Scan.Inventory.Digest ||
			!slices.Equal(staged.Result.ExpectedRepositories, reference.ExpectedRepositories) {
			return referenceApplied, fmt.Errorf("%w: batch %s/%s inventory or expected repositories", ErrBindingConflict, coverage.Scan.ID, reference.ID)
		}

		returned := make([]string, 0, len(staged.Result.Repositories))

		complete := make([]string, 0, len(staged.Result.Repositories))
		for _, result := range staged.Result.Repositories {
			returned = append(returned, result.Repository)
			if result.Complete {
				complete = append(complete, result.Repository)
			}
		}

		if !sameStringSet(returned, reference.ReturnedRepositories) || !sameStringSet(complete, reference.CompleteRepositories) {
			return referenceApplied, fmt.Errorf("%w: batch %s/%s returned or complete set", ErrBindingConflict, coverage.Scan.ID, reference.ID)
		}

		for _, result := range staged.Result.Repositories {
			if err := r.mergeRepository(coverage, result); err != nil {
				return referenceApplied, err
			}
		}

		return referenceApplied, nil
	}

	return r.missingReference(coverage), nil
}

func (r *reduction) missingReference(coverage ScanCoverageAttempt) referenceResult {
	if !r.now.Before(coverage.OccurredAt.Add(BatchRetention)) {
		return referenceExpired
	}

	return referenceAwaiting
}

func (r *reduction) checkScanDigest(scanID, inventoryDigest string) error {
	if record, ok := r.state.Scans[scanID]; ok && record.InventoryDigest != inventoryDigest {
		return fmt.Errorf("%w: scan %s inventory digest", ErrEventConflict, scanID)
	}

	for key, record := range r.state.ScanBatches {
		if record.ScanID == scanID && record.InventoryDigest != inventoryDigest {
			return fmt.Errorf("%w: scan %s inventory digest at %s", ErrEventConflict, scanID, key)
		}
	}

	return nil
}

func checkCoverageBinding(previous, current operation.Scan) error {
	if previous.Inventory.Source != current.Inventory.Source || !previous.Inventory.FetchedAt.Equal(current.Inventory.FetchedAt) ||
		!slices.Equal(previous.ExpectedRepositories, current.ExpectedRepositories) || len(previous.Batches) != len(current.Batches) {
		return fmt.Errorf("%w: scan %s coverage inputs changed across attempts", ErrBindingConflict, current.ID)
	}

	expected := make(map[string][]string, len(previous.Batches))
	for _, batch := range previous.Batches {
		expected[batch.ID] = batch.ExpectedRepositories
	}

	for _, batch := range current.Batches {
		expectedRepositories, ok := expected[batch.ID]
		if !ok || !slices.Equal(expectedRepositories, batch.ExpectedRepositories) {
			return fmt.Errorf("%w: scan %s batch %s changed across attempts", ErrBindingConflict, current.ID, batch.ID)
		}
	}

	return nil
}

func (r *reduction) checkBatchBindings(batch operation.ScanBatchResult) error {
	expected := make(map[string]bool, len(batch.ExpectedRepositories))
	for _, name := range batch.ExpectedRepositories {
		expected[name] = true
	}

	for key, record := range r.state.ScanBatches {
		if record.ScanID != batch.ScanID || key == scanBatchKey(batch.ScanID, batch.BatchID) || len(record.Attempts) == 0 {
			continue
		}

		for _, name := range record.Attempts[0].Result.ExpectedRepositories {
			if expected[name] {
				return fmt.Errorf("%w: repository %s occurs in batches %s and %s", ErrBindingConflict, name, record.BatchID, batch.BatchID)
			}
		}
	}

	return nil
}

func scanBatchIndexPath(scanID string) string {
	return "scans/" + scanID + "/batches/index.json"
}

func (r *reduction) writeScanBatchIndex(scanID string) error {
	ids := make([]string, 0)

	for _, record := range r.state.ScanBatches {
		if record.ScanID == scanID {
			ids = append(ids, record.BatchID)
		}
	}

	slices.Sort(ids)

	return putRecord(r.changes, scanBatchIndexPath(scanID), ScanBatchIndexRecord{
		SchemaVersion: databranch.RecordSchemaVersion, ScanID: scanID, BatchIDs: ids,
	})
}

func (r *reduction) markIncompleteCoverage(scan operation.Scan) {
	coverage := make(map[string]databranch.RepositoryCoverage, len(r.state.Dashboard.Coverage))
	for _, entry := range r.state.Dashboard.Coverage {
		coverage[entry.Repository] = entry
	}

	for _, name := range scan.ExpectedRepositories {
		if coverageAttemptCompletes(scan, name) {
			continue
		}

		entry := coverage[name]
		entry.Repository = name
		entry.Stale = true
		coverage[name] = entry
	}

	r.state.Dashboard.Coverage = r.state.Dashboard.Coverage[:0]
	for _, entry := range coverage {
		r.state.Dashboard.Coverage = append(r.state.Dashboard.Coverage, entry)
	}
}

func coverageAttemptCompletes(scan operation.Scan, name string) bool {
	for _, batch := range scan.Batches {
		if slices.Contains(batch.CompleteRepositories, name) {
			return true
		}
	}

	return false
}

func (r *reduction) updateLastScan(attempt ScanCoverageAttempt, pending, expired []string) bool {
	scan := attempt.Scan

	current := r.state.Dashboard.LastScan
	if current != nil && !current.CompletedAt.IsZero() && attempt.OccurredAt.Before(current.CompletedAt) {
		return false
	}

	returned := make(map[string]bool)
	returnedBatches := 0

	for _, batch := range scan.Batches {
		if len(batch.ReturnedRepositories) > 0 {
			returnedBatches++
		}

		for _, name := range batch.ReturnedRepositories {
			returned[name] = true
		}
	}

	missing := make([]string, 0)

	for _, name := range scan.ExpectedRepositories {
		if !returned[name] {
			missing = append(missing, name)
		}
	}

	for _, batch := range scan.Batches {
		if slices.Contains(expired, batch.ID) {
			missing = append(missing, batch.ExpectedRepositories...)
		}
	}

	missing = unionStrings(missing)

	slices.Sort(pending)
	slices.Sort(expired)

	status := databranch.ScanFailed

	outcome := attempt.Outcome
	switch {
	case len(pending) > 0 || len(expired) > 0:
		status = databranch.ScanIncomplete
		outcome = operation.OutcomeScanIncomplete
	case attempt.Outcome == operation.OutcomeCompleted:
		status = databranch.ScanComplete
	case attempt.Outcome == operation.OutcomeScanIncomplete:
		status = databranch.ScanIncomplete
	}

	reason := attempt.Reason
	if len(pending) > 0 {
		reason = operation.Diagnostic(reason + " awaiting batch: " + strings.Join(pending, ", "))
	}

	if len(expired) > 0 {
		reason = operation.Diagnostic(reason + " batch result not returned within 60 days: " + strings.Join(expired, ", "))
	}

	inventory := databranch.Inventory{
		Source: scan.Inventory.Source, FetchedAt: scan.Inventory.FetchedAt,
		Digest: scan.Inventory.Digest, Repositories: len(scan.ExpectedRepositories),
	}
	if strings.HasPrefix(scan.Inventory.Source, "https://") {
		inventory.URL = scan.Inventory.Source
	}

	startedAt := scan.Inventory.FetchedAt
	if startedAt.IsZero() {
		startedAt = attempt.OccurredAt
	}

	r.state.Dashboard.LastScan = &databranch.Scan{
		ID: scan.ID, OperationID: attempt.OperationID, Status: status, Outcome: outcome,
		Reason: reason, Trigger: "workflow", Run: attempt.Run, StartedAt: startedAt, CompletedAt: attempt.OccurredAt,
		Inventory: inventory, ExpectedBatches: len(scan.Batches), ReturnedBatches: returnedBatches,
		MissingRepositories: missing,
	}
	if status == databranch.ScanComplete || status == databranch.ScanIncomplete {
		r.state.Dashboard.LastCompletedScanAt = attempt.OccurredAt
	}

	if scan.Inventory.Digest != "" {
		r.state.Dashboard.InventoryDigest = scan.Inventory.Digest
	}

	r.markAwaitingCoverage(scan, pending, expired)

	return true
}

func (r *reduction) markAwaitingCoverage(scan operation.Scan, pending, expired []string) {
	awaiting := make(map[string]bool, len(pending)+len(expired))
	for _, id := range pending {
		awaiting[id] = true
	}

	for _, id := range expired {
		awaiting[id] = true
	}

	for _, batch := range scan.Batches {
		if !awaiting[batch.ID] {
			continue
		}

		for _, name := range batch.ExpectedRepositories {
			entry, _ := r.repositoryCoverage(name)
			entry.Repository = name
			entry.Stale = true
			r.storeRepositoryCoverage(entry)
		}
	}
}
