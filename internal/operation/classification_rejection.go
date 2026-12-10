package operation

// ClassificationRejection identifies a parser-authored reason for rejecting the
// final classifier answer. Its compact JSON is the per-invocation sidecar.
// Readers independently validate these fields before displaying a diagnostic.
type ClassificationRejection struct {
	Reason string `json:"reason"`
	Line   int    `json:"line,omitempty"`
	Column int    `json:"column,omitempty"`
	Field  string `json:"field,omitempty"`
	Actual string `json:"actual,omitempty"`
}
