package databranch

import (
	"encoding/json"
	"fmt"
)

// LogLineSource identifies a retained line's original position and operation.
type LogLineSource struct {
	Line    int `json:"line"`
	Segment int `json:"segment"`
}

// JobEvidence contains immutable diagnostics acquired for one failed job.
// Complete describes acquisition, independently of provenance and enumeration.
// Historical documents are read projections and must not be rewritten using
// this fresh-acquisition encoding; missing fields remain absent in those records.
// Keep JSON fields in lexical order for collection fingerprints.
type JobEvidence struct {
	Annotations        []string        `json:"annotations"`
	Complete           bool            `json:"complete"`
	CompletedAt        string          `json:"completed_at"`
	Conclusion         string          `json:"conclusion"`
	EvidenceVersion    int             `json:"evidence_version"`
	ID                 string          `json:"id"`
	LineSources        []LogLineSource `json:"line_sources"`
	Lines              []string        `json:"lines"`
	Name               string          `json:"name"`
	OmittedDiagnostics bool            `json:"omitted_diagnostics"`
	URL                string          `json:"url"`
}

// DecodeJobEvidence reads typed acquisition values or the historical dynamic
// observation field. It preserves nil/empty slices and historical defaults,
// ignores unknown fields, and rejects incompatible field types.
// It never modifies or re-encodes the original observation document.
func DecodeJobEvidence(value any) ([]JobEvidence, error) {
	if jobs, ok := value.([]JobEvidence); ok {
		return jobs, nil
	}

	raw, err := json.Marshal(value)
	if err != nil {
		return nil, fmt.Errorf("encode job evidence: %w", err)
	}

	var jobs []JobEvidence
	if err := json.Unmarshal(raw, &jobs); err != nil {
		return nil, fmt.Errorf("decode job evidence: %w", err)
	}

	return jobs, nil
}
