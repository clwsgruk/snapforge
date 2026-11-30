package collection

import (
	"bytes"
	"encoding/json"
	"fmt"
	"slices"

	"github.com/clwsgruk/snapforge/internal/operation"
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

// CoverageBatch is the small fan-in record for one expected matrix leg. Attempt
// and digest identify the exact batch section vouched for by reconcile.
type CoverageBatch struct {
	ID                   string   `json:"id"`
	RunAttempt           int      `json:"run_attempt,omitempty"`
	ResultDigest         string   `json:"result_digest,omitempty"`
	ExpectedRepositories []string `json:"expected_repositories"`
	ReturnedRepositories []string `json:"returned_repositories"`
	CompleteRepositories []string `json:"complete_repositories"`
}

// ScanCoverage is reconcile's complete data model; observations and findings
// remain in their originating per-batch envelopes.
type ScanCoverage struct {
	ScanID               string          `json:"scan_id"`
	Inventory            InventorySource `json:"inventory"`
	ExpectedRepositories []string        `json:"expected_repositories"`
	Batches              []CoverageBatch `json:"batches"`
}

// ReconcileRequest binds stateless fan-in to original discovery artifacts and run.
type ReconcileRequest struct {
	ScanID          string
	InventorySource string
	Manifest        *Manifest
	Failure         *DiscoveryFailure
	Artifacts       []BatchArtifact
	Run             operation.Run
	RequestID       string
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

// Reconcile compares selected batch envelopes with the immutable manifest.
// Missing batches return no repository names; explicit incomplete repositories
// return coverage without creating due-work routes.
func Reconcile(request ReconcileRequest) (Reconciliation, error) {
	if request.Manifest == nil {
		return reconcileWithoutManifest(request)
	}

	manifest := *request.Manifest
	if err := manifest.Validate(); err != nil {
		return Reconciliation{}, err
	}

	if request.ScanID != "" && request.ScanID != manifest.ScanID || manifest.ScanID != scanOperationID(request.Run) {
		return Reconciliation{}, fmt.Errorf("%w: reconcile scan ID differs from manifest or monitor run", ErrInvalidManifest)
	}

	selected := SelectBatchArtifacts(manifest, request.Run, request.RequestID, request.Artifacts)

	byBatch := make(map[string]BatchArtifact, len(selected))
	for _, artifact := range selected {
		byBatch[artifact.Envelope.ScanBatch.BatchID] = artifact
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
			CompleteRepositories: []string{},
		}

		if artifact, returned := byBatch[expected.ID]; returned {
			section := artifact.Envelope.ScanBatch

			digest, err := section.Digest()
			if err != nil {
				return Reconciliation{}, fmt.Errorf("digest accepted batch %s: %w", section.BatchID, err)
			}

			batch.RunAttempt = section.RunAttempt
			batch.ResultDigest = digest

			for _, repository := range section.Repositories {
				batch.ReturnedRepositories = append(batch.ReturnedRepositories, repository.Repository)
				if repository.Complete {
					batch.CompleteRepositories = append(batch.CompleteRepositories, repository.Repository)
				}
			}
		}

		coverage.Batches = append(coverage.Batches, batch)
	}

	missing, incomplete := scanCoverage(coverage)
	status := CoverageComplete
	reason := ""

	if len(missing) != 0 || len(incomplete) != 0 {
		status = CoverageIncomplete
		reason = fmt.Sprintf("scan coverage is incomplete: %d missing and %d incomplete repositories", len(missing), len(incomplete))
	}

	details := make([]BatchResult, 0, len(selected))
	for _, artifact := range selected {
		if artifact.Detail != nil {
			details = append(details, *artifact.Detail)
		}
	}

	return Reconciliation{
		Coverage:               coverage,
		Status:                 status,
		Reason:                 reason,
		Routes:                 BuildRoutes(manifest.ScanID, details),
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

	if !scanIdentifier.MatchString(scanID) || scanID != scanOperationID(request.Run) || publishedURL(source) != source || source == "" {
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

// SelectBatchArtifacts chooses the latest valid attempt for each expected batch.
// Every accepted envelope belongs to the same monitor run and operation. Conflicting
// sections for one batch and attempt make that batch missing.
func SelectBatchArtifacts(manifest Manifest, run operation.Run, requestID string, candidates []BatchArtifact) []BatchArtifact {
	selected := make([]BatchArtifact, 0, len(manifest.Batches))

	for _, expected := range manifest.Batches {
		var (
			best         *BatchArtifact
			bestEncoding []byte
			conflict     bool
		)

		for index := range candidates {
			candidateValue := candidates[index]
			candidate := &candidateValue

			section := candidate.Envelope.ScanBatch
			if section == nil || section.BatchID != expected.ID || candidate.Envelope.Run == nil {
				continue
			}

			if candidate.Envelope.Run.Repository != run.Repository || candidate.Envelope.Run.Workflow != run.Workflow ||
				candidate.Envelope.Run.ID != run.ID || section.RunAttempt > run.Attempt {
				continue
			}

			if candidate.Envelope.Validate() != nil || validateRunningBatchEnvelope(manifest, expected.ID, *candidate.Envelope.Run, requestID, candidate.Envelope) != nil ||
				section.ScanID != manifest.ScanID || section.InventoryDigest != manifest.Inventory.Digest ||
				section.RunAttempt != candidate.Envelope.Run.Attempt || !slices.Equal(section.ExpectedRepositories, expected.Repositories) ||
				section.Validate() != nil {
				continue
			}

			encoded, err := json.Marshal(section)
			if err != nil {
				continue
			}

			if candidate.Detail != nil {
				detail, err := candidate.Detail.Encode()
				if err != nil || validateDetailArtifact(candidate.Envelope, expected.Repositories, detail) != nil {
					candidate.Detail = nil
				}
			}

			switch {
			case best == nil || section.RunAttempt > best.Envelope.ScanBatch.RunAttempt:
				copied := *candidate
				best = &copied
				bestEncoding = encoded
				conflict = false
			case section.RunAttempt == best.Envelope.ScanBatch.RunAttempt && !bytes.Equal(encoded, bestEncoding):
				conflict = true
			}
		}

		if best != nil && !conflict {
			selected = append(selected, *best)
		}
	}

	return selected
}

func scanCoverage(coverage ScanCoverage) (missing, incomplete []string) {
	returned := make(map[string]bool)
	complete := make(map[string]bool)

	for _, batch := range coverage.Batches {
		for _, repository := range batch.ReturnedRepositories {
			returned[repository] = true
		}

		for _, repository := range batch.CompleteRepositories {
			complete[repository] = true
		}
	}

	for _, repository := range coverage.ExpectedRepositories {
		if !returned[repository] {
			missing = append(missing, repository)
		} else if !complete[repository] {
			incomplete = append(incomplete, repository)
		}
	}

	return missing, incomplete
}

// Validate checks coverage identity, digest and repository subset invariants.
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
	complete := make(map[string]bool)
	batchIDs := make(map[string]bool)

	for _, batch := range c.Batches {
		if !scanIdentifier.MatchString(batch.ID) || batchIDs[batch.ID] {
			return fmt.Errorf("%w: invalid or duplicate coverage batch", ErrInvalidManifest)
		}

		batchIDs[batch.ID] = true
		inBatch := make(map[string]bool)

		if (batch.ResultDigest == "") != (batch.RunAttempt == 0) || batch.ResultDigest != "" && !scanDigest.MatchString(batch.ResultDigest) {
			return fmt.Errorf("%w: invalid accepted batch attempt or digest", ErrInvalidManifest)
		}

		if batch.ResultDigest == "" && (len(batch.ReturnedRepositories) != 0 || len(batch.CompleteRepositories) != 0) {
			return fmt.Errorf("%w: missing batch returned coverage", ErrInvalidManifest)
		}

		for _, repository := range batch.ExpectedRepositories {
			if !expected[repository] || inBatch[repository] || assigned[repository] {
				return fmt.Errorf("%w: invalid batch assignment", ErrInvalidManifest)
			}

			inBatch[repository], assigned[repository] = true, true
		}

		batchReturned := make(map[string]bool)
		for _, repository := range batch.ReturnedRepositories {
			if !inBatch[repository] || batchReturned[repository] || returned[repository] {
				return fmt.Errorf("%w: invalid or duplicate returned repository", ErrInvalidManifest)
			}

			batchReturned[repository], returned[repository] = true, true
		}

		for _, repository := range batch.CompleteRepositories {
			if !batchReturned[repository] || complete[repository] {
				return fmt.Errorf("%w: invalid or duplicate complete repository", ErrInvalidManifest)
			}

			complete[repository] = true
		}
	}

	if len(assigned) != len(expected) {
		return fmt.Errorf("%w: expected repository is not assigned to a batch", ErrInvalidManifest)
	}

	return nil
}
