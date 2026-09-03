// Package decision converts classifications into guarded action plans.
package decision

import (
	"fmt"
	"regexp"
	"strings"

	"github.com/clwsgruk/snapcrafters-monitor/internal/failure"
	"github.com/clwsgruk/snapcrafters-monitor/internal/snapshot"
	"github.com/clwsgruk/snapcrafters-monitor/internal/workflow"
)

var runIDPattern = regexp.MustCompile(`/runs/(\d+)`)

var requiredClassificationFields = []string{
	"repo", "run_url", "workflow_role", "root_cause_summary", "class", "confidence",
	"recommended_action", "safe_to_automate", "evidence", "needs_human",
}

// PriorSuccess reports whether a deduplication key has already succeeded.
type PriorSuccess func(string) bool

// BuildActionPlan applies deterministic policy to a classification and retry state.
func BuildActionPlan(classification map[string]any, state map[string]any, now string, priorSuccess PriorSuccess) map[string]any {
	repo := normalizeRepository(textValue(classification["repo"]))
	runURL := textValue(classification["run_url"])
	runID := textValue(factValue(classification, "run_id"))
	if runID == "" {
		runID = extractRunID(runURL)
	}
	role := textValue(classification["workflow_role"])
	evidence := stringSlice(classification["evidence"])
	class := defaultText(classification["class"], "unknown")
	confidence := defaultText(classification["confidence"], "low")
	recommended := defaultText(classification["recommended_action"], "dashboard-only")
	safe, _ := classification["safe_to_automate"].(bool)
	reason := defaultText(classification["root_cause_summary"], "dashboard-only monitor finding")
	common := map[string]any{
		"repo": repo, "reason": reason, "decision_time": now,
		"inventory_collected_at": factValue(classification, "inventory_collected_at"),
		"classification": map[string]any{
			"class": class, "confidence": confidence, "safe_to_automate": safe,
			"recommended_action": recommended, "evidence": evidence,
		},
	}
	plan := func(values map[string]any) map[string]any { return mergeMaps(common, values) }
	ciKey := func(suffix string) string { return fmt.Sprintf("ci-attention:%s:%s:%s", repo, runID, suffix) }

	if number := factValue(classification, "pr_number"); number != nil || (role == "pull-request" && strings.Contains(runURL, "/pull/")) {
		prNumber := textValue(number)
		if prNumber == "" {
			prNumber = extractPathID(runURL, "/pull/")
		}
		return plan(map[string]any{"action": "dashboard-only", "dashboard_state": "open-pr", "dedupe_key": fmt.Sprintf("open-pr:%s:%s", repo, prNumber), "pr_number": prNumber, "pr_url": defaultText(factValue(classification, "pr_url"), runURL)})
	}
	if number := factValue(classification, "issue_number"); number != nil {
		issueNumber := textValue(number)
		return plan(map[string]any{"action": "comment-testing-issue", "dedupe_key": fmt.Sprintf("testing-issue-comment:%s:%s", repo, issueNumber), "issue_number": issueNumber, "issue_url": defaultText(factValue(classification, "issue_url"), runURL), "comment_body": "FYI @jnsgruk", "api_endpoint": fmt.Sprintf("/repos/%s/issues/%s/comments", repo, issueNumber)})
	}
	if scopeValue := factValue(classification, "config_scope"); role == "config-error" || scopeValue != nil {
		scope := defaultText(scopeValue, "config")
		return plan(map[string]any{"action": "dashboard-only", "dashboard_state": "config-error", "dedupe_key": fmt.Sprintf("config-error:%s:%s", repo, scope), "config_scope": scope, "run_url": runURL, "workflow_role": role})
	}
	if monitored, _ := factValue(classification, "tokenator_monitored").(bool); !monitored || textValue(factValue(classification, "repository_source")) != snapshot.RepositorySource || textValue(factValue(classification, "inventory_collected_at")) == "" {
		return plan(map[string]any{"action": "dashboard-only", "dashboard_state": "repository-provenance-unverified", "dedupe_key": ciKey("repository-provenance-unverified"), "run_url": runURL, "workflow_role": role})
	}

	if recommended == "enable-workflow" {
		workflowPath := textValue(factValue(classification, "workflow_path"))
		parts := strings.Split(workflowPath, "/")
		workflow := parts[len(parts)-1]
		workflowState := textValue(factValue(classification, "workflow_state"))
		if confidence == "high" && role == "update" && workflow != "" && strings.HasPrefix(workflowState, "disabled") {
			return plan(map[string]any{"action": "enable-workflow", "dedupe_key": fmt.Sprintf("workflow-disabled:%s:%s:%s", repo, workflow, workflowState), "workflow_path": workflow, "workflow_role": role, "workflow_state": workflowState, "api_endpoint": fmt.Sprintf("/repos/%s/actions/workflows/%s/enable", repo, workflow)})
		}
		return plan(map[string]any{"action": "dashboard-only", "dashboard_state": "workflow-enable-blocked", "dedupe_key": ciKey("workflow-enable-blocked"), "workflow_role": role, "run_url": runURL})
	}

	timeoutCandidate := timeoutRerunCandidate(evidence, role, runID, recommended, class)
	classifierRerun := class == "transient-infra" && confidence == "high" && safe && failure.HasNonGenericEvidence(evidence)
	if timeoutCandidate || classifierRerun {
		return rerunPlan(rerunInput{
			common: common, classification: classification, state: state,
			repo: repo, runURL: runURL, runID: runID, role: role, evidence: evidence,
			class: class, confidence: confidence,
			safe: safe, timeoutCandidate: timeoutCandidate, priorSuccess: priorSuccess,
		})
	}

	if workflow.EligibleRerunRole(role) && runID != "unknown" {
		key := fmt.Sprintf("workflow-rerun:%s:%s", repo, runID)
		if retryBudgetAllows(key, state, priorSuccess) {
			return plan(map[string]any{"action": "rerun", "dedupe_key": key, "run_id": runID, "run_url": runURL, "workflow_role": role, "api_endpoint": fmt.Sprintf("/repos/%s/actions/runs/%s/rerun-failed-jobs", repo, runID), "rerun_kind": "initial-failure"})
		}
	}

	if (recommended == "rerun" || recommended == "rerun-failed-jobs") && failure.HasDeterministicEvidence(evidence) {
		return plan(map[string]any{"action": "dashboard-only", "dashboard_state": "rerun-contradictory-deterministic-evidence", "dedupe_key": ciKey("rerun-contradictory-deterministic-evidence"), "run_url": runURL, "workflow_role": role})
	}
	if recommended == "rerun-failed-jobs" || class == "transient-infra" || timeoutCandidate {
		return rerunPlan(rerunInput{
			common: common, classification: classification, state: state,
			repo: repo, runURL: runURL, runID: runID, role: role, evidence: evidence,
			class: class, confidence: confidence,
			safe: safe, timeoutCandidate: timeoutCandidate, priorSuccess: priorSuccess,
		})
	}
	if class == "unknown" {
		stateName, suffix := "unknown-ci-failure", "unknown"
		if role == "pull-request" {
			stateName, suffix = "unresolved-ci", "unresolved-ci"
		}
		return plan(map[string]any{"action": "dashboard-only", "dashboard_state": stateName, "dedupe_key": ciKey(suffix), "run_url": runURL, "workflow_role": role})
	}
	if class == "transient-probable" {
		return plan(map[string]any{"action": "dashboard-only", "dashboard_state": "transient-probable", "dedupe_key": ciKey("transient-probable"), "run_url": runURL, "workflow_role": role})
	}
	if class == "classifier-unavailable" || recommended == "classifier-unavailable" {
		return plan(map[string]any{"action": "notify", "dedupe_key": ciKey("classifier-unavailable"), "notification_kind": "classifier-unavailable", "items": []any{map[string]any{"url": runURL}}, "workflow_role": role})
	}
	if recommended == "notify" || recommended == "notify-human" {
		return plan(map[string]any{"action": "notify", "dedupe_key": ciKey("notify"), "notification_kind": "ci-attention", "items": []any{map[string]any{"url": runURL}}, "workflow_role": role})
	}
	if recommended == "remediation-pr-needed" || class == "upstream-update-breakage" || class == "snap-recipe-breakage" || class == "store-or-review-policy" {
		targetBase := defaultText(factValue(classification, "target_base"), textValue(classification["target_base"]))
		if targetBase == "" {
			targetBase = "live-confirmation-required"
		}
		return plan(map[string]any{"action": "remediation-pr-needed", "dedupe_key": ciKey("remediation-pr-needed"), "dashboard_state": "remediation-blocked", "target_base": targetBase, "repo_url": "https://github.com/" + repo, "workflow_role": role, "run_url": runURL, "agent": "codex", "agent_model": "gpt-5.6-sol", "review_tag": "@jnsgruk"})
	}
	stateName := "unknown-ci-failure"
	if runID != "unknown" {
		stateName = "workflow-finding"
	}
	return plan(map[string]any{"action": "dashboard-only", "dashboard_state": stateName, "dedupe_key": ciKey("workflow-finding"), "run_url": runURL, "workflow_role": role})
}

// InvalidClassificationPlan returns a safe dashboard-only plan for invalid input.
func InvalidClassificationPlan(classification any) map[string]any {
	mapping, ok := classification.(map[string]any)
	if !ok {
		return map[string]any{"repo": "unknown", "action": "dashboard-only", "dashboard_state": "invalid-classification-json", "dedupe_key": "classification-invalid:non-object", "reason": "classification JSON must be an object"}
	}
	missing := make([]string, 0)
	for _, field := range requiredClassificationFields {
		if _, exists := mapping[field]; !exists {
			missing = append(missing, field)
		}
	}
	if len(missing) > 0 {
		return map[string]any{"repo": normalizeRepository(textValue(mapping["repo"])), "action": "dashboard-only", "dashboard_state": "invalid-classification-json", "dedupe_key": "classification-invalid:missing-fields", "reason": "classification missing required fields: " + strings.Join(missing, ", ")}
	}
	return nil
}

// ApplyPlanDefaults fills required safe defaults missing from plan.
func ApplyPlanDefaults(plan map[string]any, classification any, source, now string) map[string]any {
	setDefault(plan, "schema_version", 1)
	setDefault(plan, "generated_at", now)
	setDefault(plan, "dry_run", true)
	setDefault(plan, "mode", "dry-run")
	setDefault(plan, "status", "planned")
	setDefault(plan, "source", map[string]any{"classification_path": source})
	if _, exists := plan["classification"]; !exists {
		fallback := map[string]any{"class": "invalid", "confidence": "low", "safe_to_automate": false, "recommended_action": "dashboard-only", "evidence": []string{}}
		if mapping, ok := classification.(map[string]any); ok {
			fallback = map[string]any{"class": defaultText(mapping["class"], "invalid"), "confidence": defaultText(mapping["confidence"], "low"), "safe_to_automate": boolValue(mapping["safe_to_automate"]), "recommended_action": defaultText(mapping["recommended_action"], "dashboard-only"), "evidence": stringSlice(mapping["evidence"])}
		}
		plan["classification"] = fallback
	}
	return plan
}

type rerunInput struct {
	common, classification, state map[string]any
	repo, runURL, runID, role     string
	evidence                      []string
	class, confidence             string
	safe, timeoutCandidate        bool
	priorSuccess                  PriorSuccess
}

func rerunPlan(input rerunInput) map[string]any {
	common, classification, state := input.common, input.classification, input.state
	repo, runURL, runID, role := input.repo, input.runURL, input.runID, input.role
	evidence := input.evidence
	class, confidence := input.class, input.confidence
	safe, timeoutCandidate, priorSuccess := input.safe, input.timeoutCandidate, input.priorSuccess
	knownBypass := failure.IsKnownTransientEvidence(evidence)
	inventoryTime := textValue(factValue(classification, "inventory_collected_at"))
	key := fmt.Sprintf("workflow-rerun:%s:%s", repo, runID)
	if knownBypass {
		key = fmt.Sprintf("workflow-rerun-known-transient:%s:%s:%s", repo, runID, safeName(inventoryTime))
	} else if timeoutCandidate {
		key = fmt.Sprintf("workflow-rerun-timeout:%s:%s:%s", repo, runID, safeName(inventoryTime))
	}
	plan := func(values map[string]any) map[string]any { return mergeMaps(common, values) }
	ciKey := func(suffix string) string { return fmt.Sprintf("ci-attention:%s:%s:%s", repo, runID, suffix) }
	if evidenceGenericOnly(evidence) {
		return plan(map[string]any{"action": "dashboard-only", "dashboard_state": "generic-exit-code-only", "dedupe_key": ciKey("generic-exit-code-only"), "run_url": runURL, "workflow_role": role})
	}
	if !knownBypass && !timeoutCandidate && !retryBudgetAllows(key, state, priorSuccess) {
		return plan(map[string]any{"action": "dashboard-only", "dashboard_state": "rerun-budget-exhausted", "dedupe_key": ciKey("retry-budget-exhausted"), "run_url": runURL, "workflow_role": role})
	}
	qualified := (class == "transient-infra" && confidence == "high" && safe && failure.HasNonGenericEvidence(evidence)) || timeoutCandidate
	if qualified && workflow.EligibleRerunRole(role) && runID != "unknown" {
		kind := "transient-infra"
		if timeoutCandidate {
			kind = "timeout"
		} else if knownBypass {
			kind = "known-transient-infra"
		}
		return plan(map[string]any{"action": "rerun", "dedupe_key": key, "run_id": runID, "run_url": runURL, "workflow_role": role, "api_endpoint": fmt.Sprintf("/repos/%s/actions/runs/%s/rerun-failed-jobs", repo, runID), "rerun_kind": kind})
	}
	stateName := "workflow-finding"
	if class == "transient-probable" {
		stateName = "transient-probable"
	}
	return plan(map[string]any{"action": "dashboard-only", "dashboard_state": stateName, "dedupe_key": ciKey(stateName), "run_url": runURL, "workflow_role": role})
}

func retryBudgetAllows(key string, state map[string]any, priorSuccess PriorSuccess) bool {
	limit, used := 1, 0
	if budgets, ok := state["retry_budget"].(map[string]any); ok {
		if budget, ok := budgets[key].(map[string]any); ok {
			limit = intValue(budget["limit"], 1)
			used = intValue(budget["used"], 0)
		}
	}
	return used < limit && (priorSuccess == nil || !priorSuccess(key))
}

func timeoutRerunCandidate(evidence []string, role, runID, recommended, class string) bool {
	return failure.HasTimeoutEvidence(evidence) && !failure.HasDeterministicEvidence(evidence) && workflow.EligibleRerunRole(role) && runID != "unknown" && (recommended == "rerun-failed-jobs" || recommended == "dashboard-only") && (class == "transient-infra" || class == "transient-probable" || class == "unknown") && !evidenceGenericOnly(evidence)
}

func evidenceGenericOnly(evidence []string) bool {
	return len(evidence) > 0 && !failure.HasNonGenericEvidence(evidence)
}
func factValue(classification map[string]any, key string) any {
	if facts, ok := classification["source_facts"].(map[string]any); ok {
		return facts[key]
	}
	return nil
}

func normalizeRepository(repo string) string {
	repo = strings.TrimSpace(repo)
	if repo == "" {
		return "unknown"
	}
	if repo != "unknown" && !strings.HasPrefix(repo, "snapcrafters/") {
		return "snapcrafters/" + repo
	}
	return repo
}

func extractRunID(url string) string {
	match := runIDPattern.FindStringSubmatch(url)
	if len(match) == 2 {
		return match[1]
	}
	return "unknown"
}

func extractPathID(url, marker string) string {
	tail := strings.SplitN(url, marker, 2)
	if len(tail) != 2 {
		return "unknown"
	}
	value := strings.Split(tail[1], "/")[0]
	for _, character := range value {
		if character < '0' || character > '9' {
			return "unknown"
		}
	}
	if value == "" {
		return "unknown"
	}
	return value
}

func mergeMaps(base, values map[string]any) map[string]any {
	merged := make(map[string]any, len(base)+len(values))
	for key, value := range base {
		merged[key] = value
	}
	for key, value := range values {
		merged[key] = value
	}
	return merged
}

func textValue(value any) string {
	if value == nil {
		return ""
	}
	return fmt.Sprint(value)
}
func defaultText(value any, fallback string) string {
	if text := textValue(value); text != "" {
		return text
	}
	return fallback
}
func stringSlice(value any) []string {
	items, ok := value.([]any)
	if !ok {
		if strings, ok := value.([]string); ok {
			return strings
		}
		return []string{}
	}
	result := make([]string, 0, len(items))
	for _, item := range items {
		if text, ok := item.(string); ok {
			result = append(result, text)
		}
	}
	return result
}
func intValue(value any, fallback int) int {
	switch number := value.(type) {
	case float64:
		return int(number)
	case int:
		return number
	default:
		return fallback
	}
}
func boolValue(value any) bool { result, _ := value.(bool); return result }
func setDefault(mapping map[string]any, key string, value any) {
	if _, exists := mapping[key]; !exists {
		mapping[key] = value
	}
}

var unsafeName = regexp.MustCompile(`[^A-Za-z0-9_.-]+`)

func safeName(value string) string {
	value = strings.Trim(unsafeName.ReplaceAllString(value, "-"), "-")
	if len(value) > 160 {
		value = value[:160]
	}
	if value == "" {
		return "unknown"
	}
	return value
}
