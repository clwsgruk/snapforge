package classification

import (
	"errors"
	"strings"

	"github.com/clwsgruk/snapcrafters-monitor/internal/snapshot"
)

// MakeFindings extracts classifiable findings from an observation document.
func MakeFindings(observation map[string]any) ([]map[string]any, error) {
	if _, ok := observation["failed_runs"]; !ok {
		if _, issues := observation["testing_issues"]; !issues {
			if _, prs := observation["open_pull_requests"]; !prs {
				return nil, errors.New("observation JSON must be a collector observation object")
			}
		}
	}
	context := map[string]any{"collected_at": observation["collected_at"], "repository_source": observation["repository_source"], "workflow_roles_in_scope": observation["workflow_roles_in_scope"], "collector_errors": defaultList(observation["collector_errors"]), "inventory_path": observation["inventory_path"]}
	findings := []map[string]any{}
	appendFinding := func(kind, repo, url, role, key string, item map[string]any) {
		findings = append(findings, map[string]any{"key": key, "finding_type": kind, "repo": repo, "run_url": url, "workflow_role": role, "observation": item, "relevant_context": context})
	}
	for _, item := range objectList(observation["failed_runs"]) {
		repo := defaultText(item["repo"], "unknown")
		id := defaultText(firstValue(item, "id", "run_id"), "unknown")
		attempt := defaultText(firstValue(item, "run_attempt", "attempt"), "1")
		appendFinding("failed-run", repo, firstText(item, "html_url", "run_url"), workflowRole(item), "failed-run-"+safe(repo)+"-"+safe(id)+"-attempt-"+safe(attempt), item)
	}
	for _, item := range objectList(observation["testing_issues"]) {
		repo := defaultText(item["repo"], "unknown")
		number := defaultText(item["number"], "unknown")
		appendFinding("testing-issue", repo, text(item["url"]), "testing-issue", "testing-issue-"+safe(repo)+"-"+safe(number), item)
	}
	for _, item := range objectList(observation["open_pull_requests"]) {
		repo := defaultText(item["repo"], "unknown")
		number := defaultText(item["number"], "unknown")
		appendFinding("open-pr-inventory", repo, text(item["url"]), "open-pr-inventory", "open-pr-"+safe(repo)+"-"+safe(number), item)
	}
	for _, item := range objectList(observation["workflows"]) {
		if !strings.HasPrefix(text(item["state"]), "disabled") || workflowRole(item) != "update" {
			continue
		}
		repo := defaultText(item["repo"], "unknown")
		id := defaultText(firstValue(item, "id", "path"), "unknown")
		appendFinding("disabled-workflow", repo, text(item["html_url"]), "update", "disabled-workflow-"+safe(repo)+"-"+safe(id), item)
	}
	for _, item := range objectList(observation["config_errors"]) {
		scope := defaultText(item["scope"], "config")
		repo := defaultText(item["repo"], "snapcrafters/tokenator")
		url := text(item["url"])
		if url != "" {
			url += "#" + safe(scope) + "-" + truncate(safe(text(item["message"])), 40)
		}
		appendFinding("config-error", repo, url, "config-error", "config-error-"+safe(scope)+"-"+safe(text(item["message"])), item)
	}
	repositories, valid := stringList(observation["tokenator_repositories"])
	valid = valid && text(observation["repository_source"]) == snapshot.RepositorySource && validConfigErrors(observation["config_errors"])
	monitored := map[string]bool{}
	if valid {
		for _, repo := range repositories {
			monitored[repo] = true
		}
	}
	for _, finding := range findings {
		repo := strings.TrimPrefix(normalizeRepository(text(finding["repo"])), "snapcrafters/")
		finding["tokenator_monitored"] = monitored[repo]
		if valid {
			finding["repository_source"] = observation["repository_source"]
			finding["inventory_collected_at"] = observation["collected_at"]
		} else {
			finding["repository_source"] = ""
			finding["inventory_collected_at"] = ""
		}
	}
	return findings, nil
}

// SourceFacts returns the provenance facts retained with a classification.
func SourceFacts(finding map[string]any) map[string]any {
	item, _ := finding["observation"].(map[string]any)
	facts := map[string]any{}
	if finding["tokenator_monitored"] == true {
		facts["tokenator_monitored"] = true
		facts["repository_source"] = finding["repository_source"]
		facts["inventory_collected_at"] = finding["inventory_collected_at"]
	}
	put := func(key string, value any) {
		if value != nil && text(value) != "" {
			facts[key] = value
		}
	}
	switch text(finding["finding_type"]) {
	case "disabled-workflow":
		put("workflow_id", item["id"])
		put("workflow_path", item["path"])
		put("workflow_state", item["state"])
	case "config-error":
		put("config_scope", item["scope"])
		put("config_source", item["source"])
		put("config_message", item["message"])
	case "testing-issue":
		put("issue_number", item["number"])
		put("issue_url", firstValue(item, "url", "html_url"))
	case "open-pr-inventory":
		put("pr_number", item["number"])
		put("pr_url", firstValue(item, "url", "html_url"))
	default:
		put("run_id", firstValue(item, "id", "run_id"))
		put("run_attempt", firstValue(item, "run_attempt", "attempt"))
		put("workflow_id", item["workflow_id"])
		put("workflow_path", firstValue(item, "path", "workflow_path"))
		if details, ok := item["details"].(map[string]any); ok {
			for _, job := range objectList(details["failed_jobs"]) {
				if name := text(job["name"]); name != "" {
					put("first_failing_job", name)
					break
				}
			}
		}
	}
	return facts
}
