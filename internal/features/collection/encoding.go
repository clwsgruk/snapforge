// Package collection gathers GitHub and Tokenator observations.
package collection

import (
	"errors"
	"fmt"
	"os"
	"path/filepath"
	"sort"
	"strconv"
	"strings"

	"github.com/clwsgruk/snapcrafters-monitor/internal/diagnostic"
	"github.com/clwsgruk/snapcrafters-monitor/internal/jsonfile"
)

func collectorError(now, scope, message, stderr string) map[string]any {
	item := map[string]any{"collected_at": now, "scope": diagnostic.Render(scope), "message": diagnostic.Render(message)}
	if stderr != "" {
		item["stderr"] = diagnostic.Render(strings.TrimSpace(stderr))
	}
	return item
}
func trimLines(value string, limit int) []string {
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
	selected := append([]string{}, lines[:head]...)
	for _, line := range lines {
		lower := strings.ToLower(line)
		if strings.Contains(lower, "error") || strings.Contains(lower, "failed") || strings.Contains(lower, "timed out") {
			selected = append(selected, line)
		}
	}
	selected = append(selected, lines[len(lines)-tail:]...)
	unique := []string{}
	seen := map[string]bool{}
	for _, line := range selected {
		if !seen[line] && len(unique) < limit {
			seen[line] = true
			unique = append(unique, line)
		}
	}
	return unique
}
func trueKeys(values map[string]bool) []string {
	result := []string{}
	for key, value := range values {
		if value {
			result = append(result, key)
		}
	}
	sort.Strings(result)
	return result
}
func readOptionalObject(path string) (map[string]any, error) {
	var value map[string]any
	if err := jsonfile.Read(path, &value); errors.Is(err, os.ErrNotExist) {
		return map[string]any{}, nil
	} else if err != nil {
		return nil, err
	}
	if value == nil {
		return nil, fmt.Errorf("decode %s: expected JSON object", filepath.Base(path))
	}
	return value, nil
}
func writeJSON(path string, value any) error {
	return jsonfile.Write(path, value, 0o640)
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
