package collection

import (
	"fmt"
	"slices"
)

// CoverageStatus describes fan-in independently of the operation envelope schema.
type CoverageStatus string

const (
	// CoverageComplete means every expected repository returned a complete result.
	CoverageComplete CoverageStatus = "complete"
	// CoverageIncomplete means at least one batch or repository is missing or incomplete.
	CoverageIncomplete CoverageStatus = "incomplete"
	// CoverageInventoryUnavailable means discovery produced no trustworthy manifest.
	CoverageInventoryUnavailable CoverageStatus = "inventory-unavailable"
	// CoverageWorkerError means discovery produced neither a manifest nor a failure result.
	CoverageWorkerError CoverageStatus = "worker-error"
)

// CoverageBatch is the small fan-in record for one expected matrix leg.
type CoverageBatch struct {
	ID                   string   `json:"id"`
	ExpectedRepositories []string `json:"expected_repositories"`
	ReturnedRepositories []string `json:"returned_repositories"`
}

// ScanCoverage is reconcile's complete data model; observations and findings
// remain in their originating per-batch envelopes.
type ScanCoverage struct {
	ScanID               string          `json:"scan_id"`
	Inventory            InventorySource `json:"inventory"`
	ExpectedRepositories []string        `json:"expected_repositories"`
	Batches              []CoverageBatch `json:"batches"`
}

// ReconcileRequest binds stateless fan-in to original discovery artifacts.
type ReconcileRequest struct {
	ScanID          string
	InventorySource string
	Manifest        *Manifest
	Failure         *DiscoveryFailure
	Results         []BatchResult
}

// Reconciliation contains coverage, a recoverable due-work sidecar and summary diagnostics.
type Reconciliation struct {
	Coverage               ScanCoverage
	Status                 CoverageStatus
	Reason                 string
	Routes                 RouteFile
	MissingRepositories    []string
	IncompleteRepositories []string
}

// Reconcile compares selected batch results with the immutable manifest. Missing
// batches return no repository names; explicit incomplete repositories return
// coverage without creating due-work routes.
func Reconcile(request ReconcileRequest) (Reconciliation, error) {
	if request.Manifest == nil {
		return reconcileWithoutManifest(request)
	}

	manifest := *request.Manifest
	if err := manifest.Validate(); err != nil {
		return Reconciliation{}, err
	}

	if request.ScanID != "" && request.ScanID != manifest.ScanID {
		return Reconciliation{}, fmt.Errorf("%w: reconcile scan ID differs from manifest", ErrInvalidManifest)
	}

	selected := SelectBatchResults(manifest, request.Results)

	byBatch := make(map[string]BatchResult, len(selected))
	for _, result := range selected {
		byBatch[result.BatchID] = result
	}

	coverage := ScanCoverage{
		ScanID:               manifest.ScanID,
		Inventory:            manifest.Inventory,
		ExpectedRepositories: manifest.Repositories(),
		Batches:              make([]CoverageBatch, 0, len(manifest.Batches)),
	}

	for _, expected := range manifest.Batches {
		batch := CoverageBatch{
			ID:                   expected.ID,
			ExpectedRepositories: slices.Clone(expected.Repositories),
			ReturnedRepositories: []string{},
		}

		if result, returned := byBatch[expected.ID]; returned {
			for _, repository := range result.Repositories {
				batch.ReturnedRepositories = append(batch.ReturnedRepositories, repository.Repository)
			}
		}

		coverage.Batches = append(coverage.Batches, batch)
	}

	missing, incomplete := scanCoverage(coverage, selected)
	status := CoverageComplete
	reason := ""

	if len(missing) != 0 || len(incomplete) != 0 {
		status = CoverageIncomplete
		reason = fmt.Sprintf("scan coverage is incomplete: %d missing and %d incomplete repositories", len(missing), len(incomplete))
	}

	return Reconciliation{
		Coverage:               coverage,
		Status:                 status,
		Reason:                 reason,
		Routes:                 BuildRoutes(manifest.ScanID, selected),
		MissingRepositories:    missing,
		IncompleteRepositories: incomplete,
	}, nil
}

func reconcileWithoutManifest(request ReconcileRequest) (Reconciliation, error) {
	scanID := request.ScanID
	source := request.InventorySource
	status := CoverageWorkerError
	reason := "discovery did not produce a manifest or an inventory-unavailable result"

	if request.Failure != nil {
		if err := request.Failure.Validate(); err != nil {
			return Reconciliation{}, err
		}

		if scanID != "" && scanID != request.Failure.ScanID {
			return Reconciliation{}, fmt.Errorf("%w: discovery failure scan ID mismatch", ErrInvalidInventory)
		}

		scanID = request.Failure.ScanID
		source = request.Failure.InventorySource
		status = CoverageInventoryUnavailable
		reason = discoveryErrorMessage
	}

	if !scanIdentifier.MatchString(scanID) || publishedURL(source) != source || source == "" {
		return Reconciliation{}, fmt.Errorf("%w: reconcile discovery identity is invalid", ErrInvalidInventory)
	}

	coverage := ScanCoverage{
		ScanID:               scanID,
		Inventory:            InventorySource{URL: source},
		ExpectedRepositories: []string{},
		Batches:              []CoverageBatch{},
	}

	return Reconciliation{
		Coverage: coverage,
		Status:   status,
		Reason:   reason,
		Routes:   RouteFile{SchemaVersion: RouteSchemaVersion, ScanID: scanID, Routes: []WorkRoute{}},
	}, nil
}

// SelectBatchResults chooses the highest valid attempt for each expected batch.
// Equal-attempt conflicts and all binding mismatches fail closed.
func SelectBatchResults(manifest Manifest, candidates []BatchResult) []BatchResult {
	selected := make([]BatchResult, 0, len(manifest.Batches))

	for _, expected := range manifest.Batches {
		var (
			best         *BatchResult
			bestEncoding []byte
			conflict     bool
		)

		for index := range candidates {
			candidate := &candidates[index]
			if candidate.BatchID != expected.ID {
				continue
			}

			if candidate.ScanID != manifest.ScanID || candidate.InventoryDigest != manifest.Inventory.Digest ||
				!candidate.matchesRepositories(expected.Repositories) || candidate.Validate() != nil {
				continue
			}

			encoded, err := candidate.Encode()
			if err != nil {
				continue
			}

			switch {
			case best == nil || candidate.RunAttempt > best.RunAttempt:
				copied := *candidate
				best = &copied
				bestEncoding = encoded
				conflict = false
			case candidate.RunAttempt == best.RunAttempt && !slices.Equal(encoded, bestEncoding):
				conflict = true
			}
		}

		if best != nil && !conflict {
			selected = append(selected, *best)
		}
	}

	return selected
}

func scanCoverage(coverage ScanCoverage, results []BatchResult) (missing, incomplete []string) {
	returned := make(map[string]bool)

	for _, batch := range coverage.Batches {
		for _, repository := range batch.ReturnedRepositories {
			returned[repository] = true
		}
	}

	for _, repository := range coverage.ExpectedRepositories {
		if !returned[repository] {
			missing = append(missing, repository)
		}
	}

	for _, result := range results {
		for _, repository := range result.Repositories {
			if !repository.Complete {
				incomplete = append(incomplete, repository.Repository)
			}
		}
	}

	return missing, incomplete
}

// Validate checks coverage identity and uniqueness before an envelope adapter runs.
func (c ScanCoverage) Validate() error {
	if !scanIdentifier.MatchString(c.ScanID) || len(c.ExpectedRepositories) > MaxRepositories || len(c.Batches) > MaxBatches {
		return fmt.Errorf("%w: invalid coverage header", ErrInvalidManifest)
	}

	expected := make(map[string]bool)
	for _, repository := range c.ExpectedRepositories {
		if !contentsRepositoryName(repository) || expected[repository] {
			return fmt.Errorf("%w: invalid or duplicate expected repository", ErrInvalidManifest)
		}

		expected[repository] = true
	}

	assigned := make(map[string]bool)
	returned := make(map[string]bool)
	batchIDs := make(map[string]bool)

	for _, batch := range c.Batches {
		if !scanIdentifier.MatchString(batch.ID) || batchIDs[batch.ID] {
			return fmt.Errorf("%w: invalid or duplicate coverage batch", ErrInvalidManifest)
		}

		batchIDs[batch.ID] = true
		inBatch := make(map[string]bool)

		for _, repository := range batch.ExpectedRepositories {
			if !expected[repository] || inBatch[repository] || assigned[repository] {
				return fmt.Errorf("%w: invalid batch assignment", ErrInvalidManifest)
			}

			inBatch[repository], assigned[repository] = true, true
		}

		for _, repository := range batch.ReturnedRepositories {
			if !inBatch[repository] || returned[repository] {
				return fmt.Errorf("%w: invalid or duplicate returned repository", ErrInvalidManifest)
			}

			returned[repository] = true
		}
	}

	if len(assigned) != len(expected) {
		return fmt.Errorf("%w: expected repository is not assigned to a batch", ErrInvalidManifest)
	}

	return nil
}
