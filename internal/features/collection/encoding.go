// Package collection gathers GitHub and Tokenator observations.
package collection

import (
	"fmt"
	"sort"
	"strconv"
	"strings"
)

func collectorError(now, scope, message, stderr string) map[string]any {
	item := map[string]any{"collected_at": now, "scope": renderDiagnostic(scope), "message": renderDiagnostic(message)}
	if stderr != "" {
		item["stderr"] = renderDiagnostic(strings.TrimSpace(stderr))
	}
	return item
}

func trimLines(value string, limit int) []string {
	if limit <= 0 {
		return []string{}
	}
	lines := []string{}
	for _, line := range strings.Split(value, "\n") {
		if strings.TrimSpace(line) != "" {
			lines = append(lines, line)
		}
	}
	if len(lines) <= limit {
		return lines
	}
	head := limit / 4
	if head < 1 {
		head = 1
	}
	tail := limit / 2
	if tail < 1 {
		tail = 1
	}
	// Reserve terminal context before selecting diagnostics. Earlier benign
	// "Command errors (if any): b''" lines must not consume the entire budget.
	selected := map[int]bool{}
	for index := len(lines) - tail; index < len(lines); index++ {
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
	result := make([]string, 0, len(indices))
	for _, index := range indices {
		result = append(result, lines[index])
	}
	return result
}

func diagnosticPriority(line string) int {
	lower := strings.ToLower(line)
	for _, marker := range []string{
		"cannot ", "can't ", "no such file or directory", "does not exist", "not found",
		"permission denied", "undefined reference", "command not found", "module not found",
		"fatal:", " error:", "panic:", "segmentation fault",
		"could not find repository at path",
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

func clone(value map[string]any) map[string]any {
	result := map[string]any{}
	for key, item := range value {
		result[key] = item
	}
	return result
}

func text(value any) string {
	if value == nil {
		return ""
	}
	if number, ok := value.(float64); ok && number == float64(int64(number)) {
		return strconv.FormatInt(int64(number), 10)
	}
	return fmt.Sprint(value)
}
func truth(value any) bool { result, _ := value.(bool); return result }
