package operation

import (
	"time"

	"github.com/clwsgruk/snapforge/internal/harness"
	"github.com/clwsgruk/snapforge/internal/observation"
)

const (
	// MaxScanBytes bounds the JSON encoding of a coverage-only scan section.
	MaxScanBytes = 512 << 10
	// MaxScanBatchBytes bounds one batch result independently of the envelope cap.
	MaxScanBatchBytes = 256 << 10
	// MaxScanBatches bounds the batch coverage entries in one scan.
	MaxScanBatches = 128
	// MaxScanRepositories bounds expected repositories in a scan.
	MaxScanRepositories = 512
	// MaxScanBatchRepositories bounds one job's fan-out unit.
	MaxScanBatchRepositories = 10
	// MaxRepositoryScanBytes bounds one encoded repository result.
	MaxRepositoryScanBytes = 24 << 10
	// MaxRecordSummaryRunes bounds finding and classification summaries.
	MaxRecordSummaryRunes = 500
	// MaxRepositoryFindings bounds findings in one repository result.
	MaxRepositoryFindings = 128
	// MaxRepositoryClassifications bounds classifications in one repository result.
	MaxRepositoryClassifications = 128
	// MaxClassificationEvidence bounds retained evidence lines per classification.
	MaxClassificationEvidence = 4
	// MaxClassificationEvidenceRunes bounds each retained evidence line. Complete
	// excerpts belong in redacted artifacts referenced by digest.
	MaxClassificationEvidenceRunes = 300
	// MaxRepositoryReasonRunes bounds an incomplete repository's diagnostic.
	MaxRepositoryReasonRunes = 300
)

// Scan is the small, coverage-only body submitted by reconcile. ID remains
// stable across retries of the same scan, while each run attempt uses a new
// event ID. Inventory.Digest binds all batch bodies; a different digest for the
// same scan ID is a conflict.
type Scan struct {
	ID                   string        `json:"id"`
	Inventory            ScanInventory `json:"inventory"`
	ExpectedRepositories []string      `json:"expected_repositories"`
	Batches              []ScanBatch   `json:"batches"`
}

// ScanInventory binds every batch in a scan to the same fetched manifest. A
// failed fetch may omit Digest and FetchedAt together; a fetched manifest,
// including one that later fails parsing, carries both.
type ScanInventory struct {
	Source    string    `json:"source"`
	Digest    string    `json:"digest,omitempty"`
	FetchedAt time.Time `json:"fetched_at,omitzero"`
}

// ScanBatch references one staged result by batch ID, run attempt and the
// canonical digest of its ScanBatchResult. ReturnedRepositories lists all
// result repositories, including typed incomplete results. CompleteRepositories
// is the subset whose Complete flag is true. The reducer checks all of these
// bindings before applying the staged result.
type ScanBatch struct {
	ID                   string   `json:"id"`
	RunAttempt           int      `json:"run_attempt"`
	ResultDigest         string   `json:"result_digest"`
	ExpectedRepositories []string `json:"expected_repositories"`
	ReturnedRepositories []string `json:"returned_repositories"`
	CompleteRepositories []string `json:"complete_repositories"`
}

// ScanBatchResult is the typed body submitted by one scan batch job. Results
// cover exactly ExpectedRepositories; a producer that would exceed the size
// budget marks affected results incomplete instead of emitting an invalid body.
type ScanBatchResult struct {
	ScanID               string           `json:"scan_id"`
	InventoryDigest      string           `json:"inventory_digest"`
	RunAttempt           int              `json:"run_attempt"`
	BatchID              string           `json:"batch_id"`
	ExpectedRepositories []string         `json:"expected_repositories"`
	Repositories         []RepositoryScan `json:"repositories"`
}

// RepositoryScan is the result for one repository. Observation is the same
// type exposed as snapshot.Observation. Findings and Classifications are
// accepted only for complete repositories: an absent finding therefore means
// resolved only after reconcile also marks the repository complete.
type RepositoryScan struct {
	Repository            string                   `json:"repository"`
	Complete              bool                     `json:"complete"`
	Reason                string                   `json:"reason,omitempty"`
	Observation           *observation.Observation `json:"observation,omitempty"`
	Findings              []harness.Finding        `json:"findings,omitempty"`
	Classifications       []harness.Classification `json:"classifications,omitempty"`
	ClassificationSources []ClassificationSource   `json:"classification_sources,omitempty"`
}
