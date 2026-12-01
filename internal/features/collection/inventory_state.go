package collection

import (
	"bytes"
	"encoding/json"

	"github.com/clwsgruk/snapforge/internal/observation"
)

func withoutPullRequests(items []map[string]any) []map[string]any {
	issues := make([]map[string]any, 0, len(items))
	for _, item := range items {
		if item["pull_request"] == nil {
			issues = append(issues, item)
		}
	}

	return issues
}

func normalizePullRequest(item map[string]any) {
	item["url"] = item["html_url"]
	item["isDraft"] = item["draft"]
	item["updatedAt"] = item["updated_at"]

	item["createdAt"] = item["created_at"]
	if base, ok := item["base"].(map[string]any); ok {
		item["baseRefName"] = base["ref"]
	}

	if head, ok := item["head"].(map[string]any); ok {
		item["headRefName"] = head["ref"]
		item["headRefOid"] = head["sha"]
	}
}

// convertJSONItems projects inventory entries individually, retaining the same
// numeric decoding as convertJSON and a nonnil slice for an empty inventory.
func convertJSONItems[Target, Source any](items []Source) ([]Target, error) {
	result := make([]Target, len(items))
	for i, item := range items {
		if err := convertJSON(item, &result[i]); err != nil {
			return nil, err
		}
	}

	return result, nil
}

func encodeInventory[Source any](items []Source) ([]any, error) {
	result, err := convertJSONItems[map[string]any](items)
	if err != nil {
		return nil, err
	}

	return mapsToAny(result), nil
}

func decodeWorkflow(item map[string]any) (observation.Workflow, error) {
	var value observation.Workflow

	convertJSONErr := convertJSON(item, &value)
	if convertJSONErr != nil {
		return observation.Workflow{}, convertJSONErr
	}

	return value, nil
}

func convertJSON(source, target any) error {
	data, err := json.Marshal(source)
	if err != nil {
		return err
	}

	// Marshal has already validated the complete input. Preserve exact numeric
	// tokens when projecting typed inventory values back into dynamic fields.
	decoder := json.NewDecoder(bytes.NewReader(data))
	decoder.UseNumber()

	return decoder.Decode(target)
}

func mapsToAny(items []map[string]any) []any {
	result := make([]any, len(items))
	for i, item := range items {
		result[i] = item
	}

	return result
}

func mergeRuns(groups ...[]map[string]any) []map[string]any {
	order := []string{}
	merged := map[string]map[string]any{}

	for _, group := range groups {
		for _, item := range group {
			id := text(item["id"])
			if _, ok := merged[id]; !ok {
				order = append(order, id)
			}

			merged[id] = item
		}
	}

	result := []map[string]any{}
	for _, id := range order {
		result = append(result, merged[id])
	}

	return result
}
