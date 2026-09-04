package collection

import (
	"encoding/json"
	"strings"

	"github.com/clwsgruk/snapcrafters-monitor/internal/snapshot"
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

func touchInventory(inventory map[string]any, bucket string, items []any, key func(map[string]any) string, now string, scanned map[string]bool, resetResolved bool) {
	existing, ok := inventory[bucket].(map[string]any)
	if !ok {
		existing = map[string]any{}
		inventory[bucket] = existing
	}
	seen := map[string]bool{}
	for _, value := range items {
		item, ok := value.(map[string]any)
		if !ok {
			continue
		}
		identity := key(item)
		if identity == "" {
			continue
		}
		seen[identity] = true
		previous, _ := existing[identity].(map[string]any)
		first := text(previous["first_seen_at"])
		if first == "" || (resetResolved && strings.HasPrefix(text(previous["status"]), "resolved")) {
			first = now
		}
		existing[identity] = map[string]any{"status": map[bool]string{true: "observed", false: "open"}[bucket == "failed_runs"], "first_seen_at": first, "last_seen_at": now, "item": item}
	}
	for identity, value := range existing {
		if seen[identity] {
			continue
		}
		item, _ := value.(map[string]any)
		body, _ := item["item"].(map[string]any)
		if !scanned[text(body["repo"])] || text(item["status"]) != "open" && text(item["status"]) != "observed" {
			continue
		}
		item["status"], item["resolved_at"] = "resolved_by_absence", now
	}
}

func decodeRuns(items []map[string]any) ([]snapshot.WorkflowRun, error) {
	result := []snapshot.WorkflowRun{}
	for _, item := range items {
		var value snapshot.WorkflowRun
		if err := convertJSON(item, &value); err != nil {
			return nil, err
		}
		result = append(result, value)
	}
	return result, nil
}

func encodeRuns(items []snapshot.WorkflowRun) ([]any, error) {
	result := []any{}
	for _, item := range items {
		var value map[string]any
		if err := convertJSON(item, &value); err != nil {
			return nil, err
		}
		result = append(result, value)
	}
	return result, nil
}

func decodeWorkflow(item map[string]any) (snapshot.Workflow, error) {
	var value snapshot.Workflow
	if err := convertJSON(item, &value); err != nil {
		return snapshot.Workflow{}, err
	}
	return value, nil
}

func decodePullRequests(items []map[string]any) ([]snapshot.PullRequest, error) {
	result := []snapshot.PullRequest{}
	for _, item := range items {
		var value snapshot.PullRequest
		if err := convertJSON(item, &value); err != nil {
			return nil, err
		}
		result = append(result, value)
	}
	return result, nil
}

func workflowsToAny(items []snapshot.Workflow) ([]any, error) {
	result := []any{}
	for _, item := range items {
		var value map[string]any
		if err := convertJSON(item, &value); err != nil {
			return nil, err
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
	return json.Unmarshal(data, target)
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
