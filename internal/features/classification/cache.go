package classification

import (
	"crypto/sha256"
	"encoding/hex"
	"encoding/json"
	"errors"
	"fmt"
	"os"
	"regexp"
	"sort"
	"strings"
	"time"

	"github.com/clwsgruk/snapcrafters-monitor/internal/jsonfile"
	"github.com/clwsgruk/snapcrafters-monitor/internal/workflow"
)

func fingerprint(values ...any) (string, error) {
	data, err := json.Marshal(values)
	if err != nil {
		return "", fmt.Errorf("encode classification fingerprint: %w", err)
	}
	sum := sha256.Sum256(data)
	return hex.EncodeToString(sum[:]), nil
}
func readCache(path string) map[string]string {
	data, err := os.ReadFile(path)
	if err != nil {
		return map[string]string{}
	}
	var wrapper struct {
		Findings map[string]struct {
			ClassificationPath string `json:"classification_path"`
		} `json:"findings"`
	}
	if json.Unmarshal(data, &wrapper) != nil {
		return map[string]string{}
	}
	result := map[string]string{}
	for key, item := range wrapper.Findings {
		result[key] = item.ClassificationPath
	}
	return result
}
func cachedPath(cache map[string]string, key string) string {
	path := cache[key]
	if path != "" {
		if _, err := os.Stat(path); err == nil {
			return path
		}
	}
	return ""
}
func writeCache(path string, cache map[string]string) error {
	keys := make([]string, 0, len(cache))
	for key := range cache {
		keys = append(keys, key)
	}
	sort.Strings(keys)
	findings := map[string]any{}
	for _, key := range keys {
		findings[key] = map[string]any{"classification_path": cache[key]}
	}
	return writeJSON(path, map[string]any{"schema_version": 2, "updated_at": time.Now().UTC().Format(time.RFC3339), "findings": findings, "action_plans": map[string]any{}, "remediations": map[string]any{}, "cache_errors": []any{}})
}
func writeJSON(path string, value any) error {
	return jsonfile.Write(path, value, 0o640)
}
func readObject(path string) (map[string]any, error) {
	data, err := os.ReadFile(path)
	if err != nil {
		return nil, err
	}
	var value map[string]any
	if err := json.Unmarshal(data, &value); err != nil {
		return nil, err
	}
	if value == nil {
		return nil, errors.New("JSON object required")
	}
	return value, nil
}
func workflowRole(item map[string]any) string {
	if role := firstText(item, "workflow_role", "role"); role != "" {
		return role
	}
	return workflow.InferRole(text(item["path"]), firstText(item, "name", "workflow_name"), text(item["event"]), text(item["display_title"]))
}
func objectList(value any) []map[string]any {
	items, _ := value.([]any)
	result := []map[string]any{}
	for _, item := range items {
		if mapping, ok := item.(map[string]any); ok {
			result = append(result, mapping)
		}
	}
	return result
}
func stringList(value any) ([]string, bool) {
	if current, ok := value.([]string); ok {
		return current, true
	}
	items, ok := value.([]any)
	if !ok {
		return nil, false
	}
	result := []string{}
	for _, item := range items {
		current, ok := item.(string)
		if !ok || strings.TrimSpace(current) == "" {
			return nil, false
		}
		result = append(result, current)
	}
	return result, true
}
func validConfigErrors(value any) bool {
	items, ok := value.([]any)
	return ok && len(items) == 0
}
func normalizeRepository(value string) string {
	value = strings.TrimSpace(value)
	if value != "unknown" && !strings.HasPrefix(value, "snapcrafters/") {
		value = "snapcrafters/" + value
	}
	if value == "" {
		return "unknown"
	}
	return value
}
func firstValue(item map[string]any, keys ...string) any {
	for _, key := range keys {
		if value := item[key]; value != nil && text(value) != "" {
			return value
		}
	}
	return nil
}
func firstText(item map[string]any, keys ...string) string { return text(firstValue(item, keys...)) }
func defaultList(value any) any {
	if value == nil {
		return []any{}
	}
	return value
}
func defaultText(value any, fallback string) string {
	if current := text(value); current != "" {
		return current
	}
	return fallback
}
func text(value any) string {
	if value == nil {
		return ""
	}
	if number, ok := value.(float64); ok && number == float64(int64(number)) {
		return fmt.Sprintf("%d", int64(number))
	}
	return fmt.Sprint(value)
}

var unsafe = regexp.MustCompile(`[^A-Za-z0-9_.-]+`)

func safe(value string) string {
	value = strings.Trim(unsafe.ReplaceAllString(value, "-"), "-")
	if value == "" {
		return "unknown"
	}
	return truncate(value, 120)
}
func truncate(value string, limit int) string {
	if len(value) > limit {
		return value[:limit]
	}
	return value
}
func set(values ...string) map[string]bool {
	result := map[string]bool{}
	for _, value := range values {
		result[value] = true
	}
	return result
}
