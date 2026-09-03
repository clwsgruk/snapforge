package action

import (
	"errors"
	"fmt"
	"net/http"
	"strconv"
	"strings"

	"github.com/clwsgruk/snapcrafters-monitor/internal/failure"
	"github.com/clwsgruk/snapcrafters-monitor/internal/workflow"
)

func validateCommon(plan map[string]any) error {
	if number(plan["schema_version"], 0) != 1 {
		return errors.New("schema_version must be 1")
	}
	repo, err := requiredString(plan, "repo")
	if err != nil {
		return err
	}
	if !strings.HasPrefix(repo, "snapcrafters/") || strings.Count(repo, "/") != 1 || strings.Contains(repo, "..") {
		return errors.New("repo must be in snapcrafters/*")
	}
	action, err := requiredString(plan, "action")
	if err != nil {
		return err
	}
	if !allowedActions[action] {
		return fmt.Errorf("unknown action: %s", action)
	}
	_, err = requiredString(plan, "dedupe_key")
	return err
}

type apiRequest struct {
	method, endpoint string
	body             any
}

func validateWriteAllowlist(plan map[string]any) (apiRequest, error) {
	action, _ := requiredString(plan, "action")
	if !writeActions[action] {
		return apiRequest{}, fmt.Errorf("action %q is not in the --write-actions allowlist", action)
	}
	switch action {
	case "rerun":
		endpoint, err := validateRerun(plan)
		return apiRequest{method: http.MethodPost, endpoint: endpoint}, err
	case "comment-testing-issue":
		endpoint, err := validateComment(plan)
		return apiRequest{method: http.MethodPost, endpoint: endpoint, body: map[string]string{"body": text(plan["comment_body"])}}, err
	default:
		endpoint, err := validateEnable(plan)
		return apiRequest{method: http.MethodPut, endpoint: endpoint}, err
	}
}

func validateRerun(plan map[string]any) (string, error) {
	repo, err := requiredString(plan, "repo")
	if err != nil {
		return "", err
	}
	runID, err := requiredString(plan, "run_id")
	if err != nil {
		return "", err
	}
	endpoint := fmt.Sprintf("/repos/%s/actions/runs/%s/rerun-failed-jobs", repo, runID)
	if text(plan["api_endpoint"]) != endpoint {
		return endpoint, errors.New("rerun plan does not match allowlist: unexpected api_endpoint")
	}
	role := text(plan["workflow_role"])
	if !workflow.EligibleRerunRole(role) {
		return endpoint, errors.New("rerun plan does not match allowlist: workflow_role not eligible")
	}
	class := classification(plan)
	evidence := stringList(class["evidence"])
	kind := text(plan["rerun_kind"])
	if kind == "" {
		kind = "transient-infra"
	}
	if kind != "initial-failure" && failure.HasDeterministicEvidence(evidence) {
		return endpoint, errors.New("rerun plan does not match allowlist: contradictory deterministic evidence")
	}
	switch kind {
	case "initial-failure":
	case "timeout", "six-hour-timeout":
		if !map[string]bool{"transient-infra": true, "transient-probable": true, "unknown": true}[text(class["class"])] {
			return endpoint, errors.New("rerun plan does not match allowlist: timeout classifier class not eligible")
		}
		if !failure.HasTimeoutEvidence(evidence) {
			return endpoint, errors.New("rerun plan does not match allowlist: missing timeout evidence")
		}
	case "update-script-flake":
		if text(plan["dedupe_key"]) != fmt.Sprintf("workflow-rerun:%s:%s", repo, runID) {
			return endpoint, errors.New("rerun plan does not match allowlist: unexpected update-script dedupe_key")
		}
		if role != "update" || text(class["class"]) != "upstream-update-breakage" {
			return endpoint, errors.New("rerun plan does not match allowlist: update-script flake class not eligible")
		}
		if !hasUpdateScriptFlakeEvidence(evidence) {
			return endpoint, errors.New("rerun plan does not match allowlist: missing update-script flake evidence")
		}
	default:
		if text(class["class"]) != "transient-infra" || text(class["confidence"]) != "high" || class["safe_to_automate"] != true {
			return endpoint, errors.New("rerun plan does not match allowlist: classifier guardrails failed")
		}
	}
	key := text(plan["dedupe_key"])
	if kind == "timeout" || kind == "six-hour-timeout" {
		expected := fmt.Sprintf("workflow-rerun-timeout:%s:%s:%s", repo, runID, safeName(text(plan["inventory_collected_at"])))
		if key != expected {
			return endpoint, errors.New("rerun plan does not match allowlist: unexpected timeout dedupe_key")
		}
	} else if kind != "update-script-flake" {
		expected := fmt.Sprintf("workflow-rerun:%s:%s", repo, runID)
		if failure.IsKnownTransientEvidence(evidence) {
			expected = fmt.Sprintf("workflow-rerun-known-transient:%s:%s:%s", repo, runID, safeName(text(plan["inventory_collected_at"])))
			if key != expected {
				return endpoint, errors.New("rerun plan does not match allowlist: unexpected known-transient dedupe_key")
			}
		} else if key != expected {
			return endpoint, errors.New("rerun plan does not match allowlist: unexpected ordinary rerun dedupe_key")
		}
	}
	if kind != "initial-failure" && kind != "update-script-flake" && !failure.HasNonGenericEvidence(evidence) {
		return endpoint, errors.New("rerun plan does not match allowlist: missing concrete non-generic evidence")
	}
	return endpoint, nil
}

func validateEnable(plan map[string]any) (string, error) {
	repo, err := requiredString(plan, "repo")
	if err != nil {
		return "", err
	}
	if _, exists := plan["workflow_id"]; exists {
		return "", errors.New("enable-workflow plan must use workflow_path, not workflow_id")
	}
	workflow, err := requiredString(plan, "workflow_path")
	if err != nil {
		return "", err
	}
	endpoint := fmt.Sprintf("/repos/%s/actions/workflows/%s/enable", repo, workflow)
	if text(plan["api_endpoint"]) != endpoint {
		return endpoint, errors.New("enable-workflow plan does not match allowlist: unexpected api_endpoint")
	}
	if text(plan["workflow_role"]) != "update" {
		return endpoint, errors.New("enable-workflow plan does not match allowlist: workflow_role must be update")
	}
	state := text(plan["workflow_state"])
	if !strings.HasPrefix(state, "disabled") {
		return endpoint, errors.New("enable-workflow plan does not match allowlist: workflow_state must be disabled")
	}
	expected := fmt.Sprintf("workflow-disabled:%s:%s:%s", repo, workflow, state)
	if text(plan["dedupe_key"]) != expected {
		return endpoint, errors.New("enable-workflow plan does not match allowlist: unexpected dedupe_key")
	}
	return endpoint, nil
}

func validateComment(plan map[string]any) (string, error) {
	repo, err := requiredString(plan, "repo")
	if err != nil {
		return "", err
	}
	issue, err := requiredString(plan, "issue_number")
	if err != nil {
		return "", err
	}
	if _, err := strconv.Atoi(issue); err != nil {
		return "", errors.New("testing issue comment requires a numeric issue_number")
	}
	endpoint := fmt.Sprintf("/repos/%s/issues/%s/comments", repo, issue)
	if text(plan["api_endpoint"]) != endpoint {
		return endpoint, errors.New("testing issue comment does not match allowlist: unexpected api_endpoint")
	}
	if text(plan["dedupe_key"]) != fmt.Sprintf("testing-issue-comment:%s:%s", repo, issue) {
		return endpoint, errors.New("testing issue comment does not match allowlist: unexpected dedupe_key")
	}
	if text(plan["comment_body"]) != "FYI @jnsgruk" {
		return endpoint, errors.New("testing issue comment does not match allowlist: unexpected comment_body")
	}
	return endpoint, nil
}
