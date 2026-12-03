package operation

import (
	"time"

	"github.com/clwsgruk/snapforge/internal/observation"
)

const (
	// MaxScanRepositories bounds expected repositories in a scan.
	MaxScanRepositories = 512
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

// ScanInventory identifies the manifest pinned by the monitor run. A
// failed fetch may omit Digest and FetchedAt together; a fetched manifest,
// including one that later fails parsing, carries both.
type ScanInventory struct {
	Source    string    `json:"source"`
	Digest    string    `json:"digest,omitempty"`
	FetchedAt time.Time `json:"fetched_at,omitzero"`
}

// RepositoryScan is the result for one repository. Observation is the same
// type shared with the dashboard. Findings and Classifications are
// accepted only for complete repositories: an absent finding therefore means
// resolved only after a complete result for the repository.
type RepositoryScan struct {
	Repository            string                       `json:"repository"`
	Complete              bool                         `json:"complete"`
	Reason                string                       `json:"reason,omitempty"`
	Observation           *observation.Observation     `json:"observation,omitempty"`
	Findings              []observation.Finding        `json:"findings,omitempty"`
	Classifications       []observation.Classification `json:"classifications,omitempty"`
	ClassificationSources []ClassificationSource       `json:"classification_sources,omitempty"`
}
