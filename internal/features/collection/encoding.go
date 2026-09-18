// Package collection gathers GitHub and Tokenator observations.
package collection

import (
	"fmt"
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

func truth(value any) bool {
	result, _ := value.(bool)

	return result
}
