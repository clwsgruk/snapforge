package scan

import (
	"slices"
	"sort"
	"strings"

	"github.com/clwsgruk/snapforge/internal/databranch"
	"github.com/clwsgruk/snapforge/internal/triage"
)

// lineSource records original positions before excerpt selection. Segment changes
// are computed from the full log, so omitted boundaries cannot join operations.
type lineSource = databranch.LogLineSource

type logExcerpt struct {
	Lines              []string
	Sources            []lineSource
	OmittedDiagnostics bool
}

// extractFailureLog expands a diagnostic-overflow excerpt before declaring the
// evidence incomplete. The configured display budget remains the starting point;
// acquisition is bounded even for jobs with thousands of compiler diagnostics.
func extractFailureLog(value string, limit int) logExcerpt {
	excerpt := extractLog(value, limit)

	maximum := max(limit, 4096)
	for excerpt.OmittedDiagnostics && limit > 0 && limit < maximum {
		limit = min(limit*2, maximum)
		excerpt = extractLog(value, limit)
	}

	return excerpt
}

func extractLog(value string, limit int) logExcerpt {
	lines, sources := []string{}, []lineSource{}
	segment := 1

	for index, line := range strings.Split(value, "\n") {
		lower := strings.ToLower(line)
		if strings.Contains(lower, "##[group]") {
			segment++
		}

		if strings.TrimSpace(line) != "" {
			lines = append(lines, line)
			sources = append(sources, lineSource{
				Line:    index + 1,
				Segment: segment,
			})
		}

		if strings.Contains(lower, "conclusion=success") {
			segment++
		}
	}

	result := logExcerpt{
		Lines:   []string{},
		Sources: []lineSource{},
	}
	selected := selectLines(lines, sources, limit)
	included := make(map[int]bool, len(selected))

	for _, index := range selected {
		included[index] = true
		result.Lines = append(result.Lines, lines[index])
		result.Sources = append(result.Sources, sources[index])
	}

	for index, line := range lines {
		if !included[index] && diagnosticPriority(line) > 0 {
			result.OmittedDiagnostics = true
		}
	}

	return result
}

func selectLines(lines []string, sources []lineSource, limit int) []int {
	if limit <= 0 {
		return nil
	}

	if len(lines) <= limit {
		indices := make([]int, len(lines))

		for index := range lines {
			indices[index] = index
		}

		return indices
	}

	head := max(1, limit/4)
	tail := max(1, limit/2)

	// Reserve terminal context before selecting diagnostics. Earlier benign
	// "Command errors (if any): b''" lines must not consume the entire budget.
	selected := curlFailureContext(lines, sources, limit-head)

	for index := len(lines) - 1; index >= len(lines)-tail && len(selected) < max(tail, limit-head); index-- {
		selected[index] = true
	}

	// Prefer actionable diagnostics over generic wrapper failures. Include one
	// adjacent line on either side so an agent can distinguish a root cause from
	// the command which merely propagated it.
	for priority := 2; priority >= 1; priority-- {
		for index := len(lines) - 1; index >= 0 && len(selected) < limit-head; index-- {
			if diagnosticPriority(lines[index]) != priority {
				continue
			}

			start, end := index, index
			if priority == 2 {
				start, end = max(0, index-1), min(len(lines)-1, index+1)
			}

			for contextIndex := start; contextIndex <= end && len(selected) < limit-head; contextIndex++ {
				selected[contextIndex] = true
			}
		}
	}

	for index := 0; index < head && len(selected) < limit; index++ {
		selected[index] = true
	}

	indices := make([]int, 0, len(selected))

	for index := range selected {
		indices = append(indices, index)
	}

	sort.Ints(indices)

	return indices
}

// Reserve the shell group for a release lookup failure. This retains
// the URL assignment even when the command and diagnostic are many
// lines apart. Diagnostic overflow still triggers the usual bounded expansion.
func curlFailureContext(lines []string, sources []lineSource, budget int) map[int]bool {
	selected := make(map[int]bool)

	for diagnostic := len(lines) - 1; diagnostic > 0; diagnostic-- {
		exit, curlDiagnostic := triage.ReleaseLookupExit(lines, diagnostic)
		if !curlDiagnostic {
			// Include the runner's step conclusion after the failed exit.
			if _, ok := triage.ReleaseSelectionGroupEnd(lines, diagnostic); !ok || diagnostic+1 >= len(lines) {
				continue
			}

			exit = diagnostic + 1
		}

		start := diagnostic
		for start > 0 && sources[start-1].Segment == sources[exit].Segment && sources[exit].Line-sources[start-1].Line <= 50 {
			start--
		}

		if !strings.Contains(lines[start], "##[group]Run ") || exit+1-start > budget-len(selected) {
			continue
		}

		// A silent exit 1 is common. Reserve the group only if it contains
		// the release-list request the classifier needs to inspect.
		if !curlDiagnostic && !slices.ContainsFunc(lines[start:exit], func(line string) bool {
			return strings.Contains(line, "https://api.github.com/repos/") && strings.Contains(line, "/releases")
		}) {
			continue
		}

		for index := start; index <= exit; index++ {
			selected[index] = true
		}
	}

	return selected
}

func diagnosticPriority(line string) int {
	lower := strings.ToLower(line)
	// This known empty diagnostic wrapper is routine progress, not an error.
	if strings.Contains(lower, "command errors (if any): b''") {
		return 0
	}

	if triage.GitHubAccessDenied(line) {
		return 2
	}

	for _, marker := range []string{
		"cannot ", "can't ", "no such file or directory", "does not exist", "not found",
		"permission denied", "undefined reference", "command not found", "module not found",
		"fatal:", " error:", "panic:", "segmentation fault",
		"could not ", "unexpected eof", "already exists", "deprecated version",
		"requires additional permissions", "no server is currently available",
		"in progress deployment", "no snap artifact",
	} {
		if strings.Contains(lower, marker) {
			return 2
		}
	}

	for _, marker := range []string{"error", "failed", "failure", "timed out", "timeout", "not supported"} {
		if strings.Contains(lower, marker) {
			return 1
		}
	}

	return 0
}
