package snapshot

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
type JobEvidence struct {
	CompletedAt        string          `json:"completed_at"`
	ID                 string          `json:"id"`
	Name               string          `json:"name"`
	URL                string          `json:"url"`
	Conclusion         string          `json:"conclusion"`
	Lines              []string        `json:"lines"`
	Annotations        []string        `json:"annotations"`
	Complete           bool            `json:"complete"`
	EvidenceVersion    int             `json:"evidence_version"`
	LineSources        []LogLineSource `json:"line_sources"`
	OmittedDiagnostics bool            `json:"omitted_diagnostics"`
}

// MarshalJSON retains every fresh-acquisition field, including zero values.
// Collection fingerprints hash JSON bytes. Encoding the historical fixed-key
// map preserves sorted key order; ordinary struct ordering would change hashes.
func (j JobEvidence) MarshalJSON() ([]byte, error) {
	return json.Marshal(map[string]any{
		"completed_at":        j.CompletedAt,
		"id":                  j.ID,
		"name":                j.Name,
		"url":                 j.URL,
		"conclusion":          j.Conclusion,
		"lines":               j.Lines,
		"annotations":         j.Annotations,
		"complete":            j.Complete,
		"evidence_version":    j.EvidenceVersion,
		"line_sources":        j.LineSources,
		"omitted_diagnostics": j.OmittedDiagnostics,
	})
}

// DecodeJobEvidence reads typed acquisition values or the historical dynamic
// observation field. It preserves nil/empty slices and historical defaults,
// ignores unknown fields, and rejects incompatible field types.
// It never modifies or re-encodes the original observation document.
// Errors wrap the underlying JSON error once with its encode/decode operation.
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
