package collection

import (
	"bytes"
	"encoding/json"

	"github.com/clwsgruk/snapforge/internal/snapshot"
)

func makeConfigErrors(options Options, fetchOK bool, parseErrors, repositories []string) []map[string]any {
	source := options.TokenatorRepository + ":" + options.TokenatorPath
	base := map[string]any{"repo": options.TokenatorRepository, "source": source, "url": "https://github.com/" + options.TokenatorRepository + "/blob/HEAD/" + options.TokenatorPath}
	result := []map[string]any{}

	add := func(scope, message string) {
		item := clone(base)
		item["scope"], item["message"] = scope, message
		result = append(result, item)
	}
	if !fetchOK {
		add("fetch", "failed to fetch "+source)

		return result
	}

	for _, message := range parseErrors {
		add("parse", message)
	}

	if len(repositories) == 0 {
		add("parse", "no repositories parsed from "+source+"; inventory frozen this cycle")
	}

	return result
}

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

func decodeRuns(items []map[string]any) ([]snapshot.WorkflowRun, error) {
	result := []snapshot.WorkflowRun{}

	for _, item := range items {
		var value snapshot.WorkflowRun

		convertJSONErr := convertJSON(item, &value)
		if convertJSONErr != nil {
			return nil, convertJSONErr
		}

		result = append(result, value)
	}

	return result, nil
}

func encodeRuns(items []snapshot.WorkflowRun) ([]any, error) {
	result := []any{}

	for _, item := range items {
		var value map[string]any

		convertJSONErr := convertJSON(item, &value)
		if convertJSONErr != nil {
			return nil, convertJSONErr
		}

		result = append(result, value)
	}

	return result, nil
}

func decodeWorkflow(item map[string]any) (snapshot.Workflow, error) {
	var value snapshot.Workflow

	convertJSONErr := convertJSON(item, &value)
	if convertJSONErr != nil {
		return snapshot.Workflow{}, convertJSONErr
	}

	return value, nil
}

func decodePullRequests(items []map[string]any) ([]snapshot.PullRequest, error) {
	result := []snapshot.PullRequest{}

	for _, item := range items {
		var value snapshot.PullRequest

		convertJSONErr := convertJSON(item, &value)
		if convertJSONErr != nil {
			return nil, convertJSONErr
		}

		result = append(result, value)
	}

	return result, nil
}

func workflowsToAny(items []snapshot.Workflow) ([]any, error) {
	result := []any{}

	for _, item := range items {
		var value map[string]any

		convertJSONErr := convertJSON(item, &value)
		if convertJSONErr != nil {
			return nil, convertJSONErr
		}

		result = append(result, value)
	}

	return result, nil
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
