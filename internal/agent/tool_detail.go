package agent

import (
	"encoding/json"
	"strings"

	"github.com/clwsgruk/snapforge/internal/operation"
)

// OpenCode's state includes output, headers, edits and provider metadata. Only
// decode the named input field for a tool that has a public representation.
func (e streamEvent) toolDetail(key []byte) string {
	var field string

	switch e.Part.Tool {
	case "bash", "shell":
		field = "command"
	case "webfetch":
		field = "url"
	case "read", "write", "edit", "glob", "grep":
		field = "path"
	default:
		return ""
	}

	var input map[string]json.RawMessage
	if json.Unmarshal(e.Part.State.Input, &input) != nil {
		return ""
	}

	raw := input[field]
	if raw == nil && field == "path" {
		raw = input["filePath"] // Older OpenCode file tools.
	}

	var value string
	if json.Unmarshal(raw, &value) != nil || value == "" {
		return ""
	}

	summary := operation.ToolSummary(e.Part.Tool, value)
	if len(key) > 0 && (strings.Contains(value, string(key)) || strings.Contains(summary, string(key))) {
		return ""
	}

	return summary
}
