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
	if raw != nil && json.Unmarshal(raw, &value) != nil {
		return ""
	}

	var arguments operation.FileToolArgs
	if field == "path" && json.Unmarshal(e.Part.State.Input, &arguments) == nil {
		arguments.Path = value
		if detail := arguments.Summary(e.Part.Tool); detail != "" {
			if len(key) != 0 && (strings.Contains(value, string(key)) || strings.Contains(arguments.Pattern, string(key)) ||
				strings.Contains(arguments.Include, string(key)) || strings.Contains(detail, string(key))) {
				return ""
			}

			return detail
		}
	}

	summary := operation.ToolSummary(e.Part.Tool, value)
	if len(key) > 0 && (strings.Contains(value, string(key)) || strings.Contains(summary, string(key))) {
		return ""
	}

	return summary
}

// OpenCode reports file diffs in state.metadata.files after a successful edit.
// Take the named patch only. Raw outputs, file snapshots and tool inputs stay private.
func (t *sessionTranscript) recordPatches(e streamEvent, key []byte) {
	switch e.Part.Tool {
	case "edit", "patch", "apply_patch", "write":
	default:
		return
	}

	type diffFiles struct {
		Files []struct{ File, Patch string }
	}

	var metadata struct {
		diffFiles
		Metadata *diffFiles
	}
	if e.Part.State.Status != "completed" || t.patchBytes >= operation.MaxSessionPatchBytes || json.Unmarshal(e.Part.State.Metadata, &metadata) != nil {
		return
	}

	// The pinned CLI wraps plugin metadata inside its event metadata.
	files := metadata.Files
	if metadata.Metadata != nil {
		files = metadata.Metadata.Files
	}

	for _, file := range files {
		patch, ok := operation.SessionFilePatch(t.toolCount, file.File, file.Patch)
		if !ok || (len(key) > 0 && (strings.Contains(file.File, string(key)) || strings.Contains(file.Patch, string(key)))) {
			continue
		}

		size := len(patch.File) + len(patch.Diff)
		if size <= operation.MaxSessionPatchBytes-t.patchBytes {
			t.patches = append(t.patches, patch)
			t.patchBytes += size
		}
	}
}
