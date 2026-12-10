package agent

import (
	"bytes"
	"encoding/json"
	"fmt"
	"os"
	"slices"
	"strings"
)

// The adapter's stderr is private, untrusted input. Only fixed parser facts
// in the bounded sidecar for this invocation can become a public result.
type classificationRejection struct {
	Reason string `json:"reason"`
	Line   int    `json:"line,omitempty"`
	Column int    `json:"column,omitempty"`
	Field  string `json:"field,omitempty"`
	Actual string `json:"actual,omitempty"`
}

func readClassificationRejection(root *os.Root, events, status string) string {
	if !strings.HasPrefix(status, "agent-answer-") {
		return ""
	}

	if status == "agent-answer-credential" {
		return "The classifier answer was withheld because it contained a credential."
	}

	data, err := readRegular(root, events+".rejection.json", 256)
	if err != nil {
		return ""
	}

	var d classificationRejection
	if json.Unmarshal(data, &d) != nil {
		return ""
	}

	// Discard unexpected keys, duplicate fields and noncanonical values.
	canonical, err := json.Marshal(d)
	if err != nil || !bytes.Equal(bytes.TrimSpace(data), canonical) {
		return ""
	}

	message, stage := d.describe()
	if status == stage {
		return message
	}

	return ""
}

var syntaxReasons = map[string]string{
	"invalid-json":           "Invalid JSON",
	"expected-value":         "Expected a JSON value",
	"expected-colon":         "Expected a colon",
	"expected-comma":         "Expected a comma",
	"expected-property-name": "Expected a double-quoted property name",
	"extra-data":             "Extra content after JSON",
	"unterminated-string":    "Unterminated JSON string",
	"invalid-escape":         "Invalid JSON escape",
	"invalid-control":        "Invalid control character in JSON",
}

func (d classificationRejection) describe() (string, string) {
	if text, ok := syntaxReasons[d.Reason]; ok && d.Field == "" && d.Actual == "" {
		// The parser can report the position immediately after a 64 KiB answer.
		const maxPosition = 65537
		if d.Line > 0 && d.Line <= maxPosition && d.Column > 0 && d.Column <= maxPosition {
			return fmt.Sprintf("%s at line %d, column %d.", text, d.Line, d.Column), "agent-answer-json"
		}

		if d.Reason == "invalid-json" && d.Line == 0 && d.Column == 0 {
			return "The classifier answer contained invalid JSON.", "agent-answer-json"
		}
	}

	if d.Line != 0 || d.Column != 0 {
		return "", ""
	}

	if d.Field != "" || d.Actual != "" {
		return d.fieldMessage(), "agent-answer-fields"
	}

	switch d.Reason {
	case "missing-answer":
		return "The session ended without a final classifier answer.", "agent-answer-missing"
	case "too-large":
		return "The final classifier answer exceeded 64 KiB.", "agent-answer-too-large"
	case "markdown-fence":
		return "The classifier enclosed its answer in a Markdown code fence.", "agent-answer-json"
	case "duplicate-field":
		return "The classifier answer contained a duplicate JSON field.", "agent-answer-fields"
	case "unknown-field":
		return "The classifier answer contained a field outside the schema.", "agent-answer-fields"
	default:
		return "", ""
	}
}

var classifierFields = map[string]struct{ jsonType, invalid string }{
	"status":        {"string", "The status must be completed."},
	"summary":       {"string", "The summary must contain text."},
	"evidence":      {"array", ""},
	"evidence-item": {"string", "Each evidence item must contain text."},
	"disposition":   {"string", "The disposition is outside the allowed set."},
	"confidence":    {"number", "The confidence must be between 0 and 1."},
}

func (d classificationRejection) fieldMessage() string {
	knownType := slices.Contains([]string{"object", "array", "string", "number", "boolean", "null"}, d.Actual)
	if d.Reason == "expected-object" && d.Field == "" && knownType && d.Actual != "object" {
		return fmt.Sprintf("Expected a classifier JSON object. Received type %s.", d.Actual)
	}

	field, known := classifierFields[d.Field]
	if !known {
		return ""
	}

	switch d.Reason {
	case "wrong-type":
		if knownType && field.jsonType != d.Actual {
			name := strings.ReplaceAll(d.Field, "-", " ")

			return fmt.Sprintf("Expected %s for %s. Received type %s.", field.jsonType, name, d.Actual)
		}
	case "missing-field":
		if d.Actual == "" && d.Field != "evidence-item" {
			return "The classifier answer is missing the required field " + d.Field + "."
		}
	case "invalid-value":
		if d.Actual == "" {
			return field.invalid
		}
	}

	return ""
}
