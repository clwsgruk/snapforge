package operation

import (
	"io/fs"
	"regexp"
	"strconv"
	"strings"
)

// SessionPatch contains the unified diff hunks reported by one completed file tool.
// Call is the one-based tool occurrence in the published indented transcript.
type SessionPatch struct {
	Call int    `json:"call"`
	File string `json:"file"`
	Diff string `json:"diff"`
}

const (
	// MaxSessionPatchBytes bounds all file names and diffs in one session.
	MaxSessionPatchBytes = 12 << 10
	maxFilePatchBytes    = 4 << 10
)

var hunkHeader = regexp.MustCompile(`^@@ -[0-9]+(?:,([0-9]+))? \+[0-9]+(?:,([0-9]+))? @@(?: .*)?$`)

// WorkspacePatchPath returns the repository-relative spelling of an eligible tool path.
func WorkspacePatchPath(name string) string {
	name = strings.TrimPrefix(name, "/workspace/")
	for strings.HasPrefix(name, "./") {
		name = strings.TrimPrefix(name, "./")
	}

	if !fs.ValidPath(name) || name == "." || ToolSummary("edit", name) != name || strings.Contains(name, "\\") {
		return ""
	}

	for part := range strings.SplitSeq(name, "/") {
		if part == ".git" || part == ".ssh" || part == ".env" || strings.HasPrefix(part, ".env.") {
			return ""
		}
	}

	return name
}

// SessionFilePatch accepts the provider's single-file unified diff. Both file
// headers must name the advertised workspace file, including absolute spellings.
func SessionFilePatch(call int, file, raw string) (SessionPatch, bool) {
	name := WorkspacePatchPath(file)
	if name == "" || len(raw) > maxFilePatchBytes+2048 || !PublicPatchSafe([]byte(raw)) {
		return SessionPatch{}, false
	}

	headers, body, ok := strings.Cut(raw, "\n@@ ")

	lines := strings.Split(headers, "\n")
	if !ok || len(lines) < 2 {
		return SessionPatch{}, false
	}

	old, oldOK := strings.CutPrefix(lines[len(lines)-2], "--- ")
	newName, newOK := strings.CutPrefix(lines[len(lines)-1], "+++ ")
	old, _, _ = strings.Cut(old, "\t")
	newName, _, _ = strings.Cut(newName, "\t")
	match := func(header, prefix string) bool {
		return header == "/dev/null" || WorkspacePatchPath(header) == name || WorkspacePatchPath(strings.TrimPrefix(header, prefix)) == name
	}

	diff := "@@ " + body
	if !oldOK || !newOK || old == "/dev/null" && newName == old || !match(old, "a/") || !match(newName, "b/") || !publicHunks(diff) {
		return SessionPatch{}, false
	}

	return SessionPatch{Call: call, File: name, Diff: diff}, true
}

func rangeCount(n string) int {
	if n == "" {
		return 1
	}

	count, err := strconv.Atoi(n)
	if err != nil {
		return -1
	}

	return count
}

// Validate the declared ranges so a partial hunk or a second file's headers
// cannot masquerade as added or removed lines from this file.
func publicHunks(diff string) bool {
	if len(diff) > maxFilePatchBytes || !strings.HasPrefix(diff, "@@ ") || !PublicPatchSafe([]byte(diff)) || embeddedCredential.MatchString(diff) || SessionText(diff) != strings.TrimSpace(diff) {
		return false
	}

	old, added := 0, 0

	started, changed, afterLine := false, false, false

	for line := range strings.SplitSeq(strings.TrimSuffix(diff, "\n"), "\n") {
		switch {
		case strings.HasPrefix(line, "@@ "):
			header := hunkHeader.FindStringSubmatch(line)
			if header == nil || old != 0 || added != 0 || started && !changed {
				return false
			}

			old, added = rangeCount(header[1]), rangeCount(header[2])
			started, changed, afterLine = true, false, false
		case afterLine && line == `\ No newline at end of file`:
			afterLine = false
		default:
			afterLine = true

			switch {
			case strings.HasPrefix(line, "+"):
				added--
				changed = true
			case strings.HasPrefix(line, "-"):
				old--
				changed = true
			case strings.HasPrefix(line, " "):
				old--
				added--
			default:
				return false
			}
		}

		if old < 0 || added < 0 {
			return false
		}
	}

	return changed && old == 0 && added == 0
}

type patchCall struct {
	accepts bool
	file    string
}

func patchTools(transcript string) []patchCall {
	var calls []patchCall

	lines := strings.Split(transcript, "\n")
	for i, line := range lines {
		tool, found := strings.CutPrefix(line, "Tool: ")
		if !found {
			continue
		}

		var call patchCall

		switch tool {
		case "patch completed", "apply_patch completed":
			call.accepts = true
		case "edit completed", "write completed":
			if i+1 < len(lines) && strings.HasPrefix(lines[i+1], "\t") {
				call.file = WorkspacePatchPath(lines[i+1][1:])
				call.accepts = call.file != ""
			}
		}

		calls = append(calls, call)
	}

	return calls
}

// RecordedPatches requires tool positions to survive whole-transcript redaction.
// An exact truncated prefix also preserves the ordinals of its surviving calls.
func RecordedPatches(original, published string, patches []SessionPatch) []SessionPatch {
	if len(patches) == 0 {
		return nil
	}

	original = strings.TrimSpace(original)
	if original != published && (!strings.HasSuffix(published, truncationMarker) || !strings.HasPrefix(original, strings.TrimSuffix(published, truncationMarker))) {
		before, after := strings.Split(original, "\n"), strings.Split(published, "\n")
		if len(before) != len(after) {
			return nil
		}

		for i, line := range before {
			if line != after[i] && (strings.HasPrefix(line, "Tool: ") || strings.HasPrefix(after[i], "Tool: ")) {
				return nil
			}
		}
	}

	return publishedPatches(published, patches)
}

// publishedPatches drops changes whose call was lost during redaction or truncation.
// The publisher independently repeats the same checks on the canonical record.
func publishedPatches(transcript string, patches []SessionPatch) []SessionPatch {
	if len(patches) == 0 {
		return nil
	}

	calls := patchTools(transcript)

	var kept []SessionPatch

	spent, last := 0, 0
	seen := make(map[string]bool)

	for _, patch := range patches {
		if patch.Call < 1 || patch.Call > len(calls) || patch.Call < last {
			continue
		}

		call := calls[patch.Call-1]
		if !call.accepts || call.file != "" && patch.File != call.file || patch.Call == last && seen[patch.File] {
			continue
		}

		size := len(patch.Diff) + len(patch.File)
		if size > MaxSessionPatchBytes-spent || patch.File == "" || WorkspacePatchPath(patch.File) != patch.File || !publicHunks(patch.Diff) {
			continue
		}

		if patch.Call != last {
			clear(seen)
		}

		last = patch.Call
		seen[patch.File] = true
		kept = append(kept, patch)
		spent += size
	}

	return kept
}
