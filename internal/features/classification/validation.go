package classification

import (
	"crypto/sha256"
	"encoding/hex"
	"encoding/json"
	"errors"
	"fmt"
	"path/filepath"
	"strings"
)

// Validate checks a classification against the monitor's output contract.
func Validate(record map[string]any) error {
	required := []string{"repo", "run_url", "workflow_role", "root_cause_summary", "class", "confidence", "recommended_action", "safe_to_automate", "evidence", "needs_human"}
	if len(record) != len(required) {
		return errors.New("classification has missing or unexpected fields")
	}
	for _, key := range required {
		if _, ok := record[key]; !ok {
			return fmt.Errorf("missing required field: %s", key)
		}
	}
	roles := set("update", "release-to-candidate", "promote-to-stable", "pull-request", "testing-issue", "open-pr-inventory", "unknown", "config-error")
	classes := set("transient-infra", "transient-probable", "repo-permission-or-secret-breakage", "upstream-update-breakage", "snap-recipe-breakage", "store-or-review-policy", "unknown", "classifier-unavailable")
	confidence := set("low", "medium", "high")
	actions := set("rerun-failed-jobs", "enable-workflow", "remediation-pr-needed", "dashboard-only", "notify-human", "classifier-unavailable")
	if !roles[text(record["workflow_role"])] || !classes[text(record["class"])] || !confidence[text(record["confidence"])] || !actions[text(record["recommended_action"])] {
		return errors.New("classification enum value is invalid")
	}
	if _, ok := record["safe_to_automate"].(bool); !ok {
		return errors.New("safe_to_automate must be boolean")
	}
	if _, ok := record["needs_human"].(bool); !ok {
		return errors.New("needs_human must be boolean")
	}
	for _, key := range []string{"repo", "workflow_role", "root_cause_summary", "class", "confidence", "recommended_action"} {
		if strings.TrimSpace(text(record[key])) == "" {
			return fmt.Errorf("%s must be a non-empty string", key)
		}
	}
	if _, ok := record["run_url"].(string); !ok {
		return errors.New("run_url must be a string")
	}
	evidence, ok := stringList(record["evidence"])
	if !ok || len(evidence) == 0 {
		return errors.New("evidence must be non-empty strings")
	}
	safe := record["safe_to_automate"].(bool)
	human := record["needs_human"].(bool)
	action := text(record["recommended_action"])
	class := text(record["class"])
	confidenceValue := text(record["confidence"])
	if safe && (action != "rerun-failed-jobs" || class != "transient-infra" || confidenceValue != "high" || human) {
		return errors.New("safe_to_automate requires a high-confidence transient-infra rerun with no human review")
	}
	if action == "rerun-failed-jobs" && !safe {
		return errors.New("rerun-failed-jobs requires safe_to_automate")
	}
	if action == "enable-workflow" && safe {
		return errors.New("enable-workflow is authorized only by deterministic decision guardrails")
	}
	return nil
}

func unavailable(finding map[string]any, reason string) map[string]any {
	item, _ := finding["observation"].(map[string]any)
	repo := firstText(item, "repo", "repository")
	if repo == "" {
		repo = defaultText(finding["repo"], "unknown")
	}
	role := firstText(item, "workflow_role", "role")
	if role == "" {
		role = defaultText(finding["workflow_role"], "unknown")
	}
	url := firstText(item, "run_url", "html_url", "url")
	if url == "" {
		url = text(finding["run_url"])
	}
	return map[string]any{"repo": normalizeRepository(repo), "run_url": url, "workflow_role": role, "root_cause_summary": "Codex classifier unavailable or invalid: " + reason, "class": "classifier-unavailable", "confidence": "low", "recommended_action": "classifier-unavailable", "safe_to_automate": false, "evidence": []string{"classifier failure: " + reason}, "needs_human": true}
}
func classificationPath(record map[string]any, out string) (string, error) {
	repo := strings.Replace(text(record["repo"]), "snapcrafters/", "", 1)
	role := defaultText(record["workflow_role"], "unknown")
	identity, err := classificationIdentity(record)
	if err != nil {
		return "", err
	}
	return filepath.Join(out, fmt.Sprintf("classification-%s-%s-%s.json", safe(repo), safe(role), identity)), nil
}

func classificationIdentity(record map[string]any) (string, error) {
	facts, _ := record["source_facts"].(map[string]any)
	identity := map[string]any{
		"role": record["workflow_role"],
		"url":  record["run_url"],
	}
	for _, key := range []string{"run_id", "run_attempt", "issue_number", "pr_number", "workflow_id", "workflow_path", "config_scope", "config_source", "config_message"} {
		if value := facts[key]; value != nil && text(value) != "" {
			identity[key] = value
		}
	}
	payload, err := json.Marshal(identity)
	if err != nil {
		return "", fmt.Errorf("marshal classification identity: %w", err)
	}
	hash := sha256.Sum256(payload)
	return hex.EncodeToString(hash[:8]), nil
}
