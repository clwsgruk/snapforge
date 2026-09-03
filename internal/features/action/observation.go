// Package action validates, executes, and records guarded monitor actions.
package action

import (
	"context"
	"errors"
	"path/filepath"
	"strings"

	"github.com/clwsgruk/snapcrafters-monitor/internal/failure"
	"github.com/clwsgruk/snapcrafters-monitor/internal/state"
)

func latestObservation(stateDir string) (map[string]any, error) {
	store, err := state.New(stateDir)
	if err != nil {
		return nil, err
	}
	defer func() { _ = store.Close() }() // The observation is decoded before return.
	value := map[string]any{}
	_, err = store.LatestDocument(context.Background(), "observation", &value)
	if errors.Is(err, state.ErrNoDocument) {
		return map[string]any{}, nil
	}
	return value, err
}

func monitorsRepo(observation map[string]any, repo string) bool {
	if text(observation["repository_source"]) != repositorySource {
		return false
	}
	configErrors, ok := observation["config_errors"].([]any)
	if !ok || len(configErrors) != 0 {
		return false
	}
	wanted := strings.TrimPrefix(repo, "snapcrafters/")
	items, ok := observation["tokenator_repositories"].([]any)
	if !ok {
		return false
	}
	for _, item := range items {
		name, ok := item.(string)
		if !ok {
			return false
		}
		if name == wanted {
			return true
		}
	}
	return false
}

func observationMatches(observation, plan map[string]any) bool {
	repo := text(plan["repo"])
	switch text(plan["action"]) {
	case "rerun":
		for _, value := range anyList(observation["failed_runs"]) {
			item, ok := value.(map[string]any)
			if ok && text(item["repo"]) == repo && text(item["id"]) == text(plan["run_id"]) && text(item["status"]) == "completed" && map[string]bool{"failure": true, "cancelled": true, "timed_out": true}[text(item["conclusion"])] && text(item["role"]) == text(plan["workflow_role"]) {
				return true
			}
		}
	case "enable-workflow":
		for _, value := range anyList(observation["workflows"]) {
			item, ok := value.(map[string]any)
			if ok && text(item["repo"]) == repo && text(item["role"]) == "update" && text(item["state"]) == text(plan["workflow_state"]) && strings.HasPrefix(text(item["state"]), "disabled") && filepath.Base(text(item["path"])) == text(plan["workflow_path"]) {
				return true
			}
		}
	case "comment-testing-issue":
		for _, value := range anyList(observation["testing_issues"]) {
			item, ok := value.(map[string]any)
			if ok && text(item["repo"]) == repo && text(item["number"]) == text(plan["issue_number"]) {
				return true
			}
		}
	}
	return false
}

func retryBudgetAllows(state map[string]any, key string) bool {
	budgets, _ := state["retry_budget"].(map[string]any)
	budget, _ := budgets[key].(map[string]any)
	return number(budget["used"], 0) < number(budget["limit"], 1)
}

func rerunBypassesBudget(plan map[string]any) bool {
	kind := text(plan["rerun_kind"])
	if kind == "timeout" || kind == "six-hour-timeout" {
		return true
	}
	return kind != "update-script-flake" && failure.IsKnownTransientEvidence(stringList(classification(plan)["evidence"]))
}

func priorSuccess(stateDir, key string) (bool, error) {
	store, err := state.New(stateDir)
	if err != nil {
		return false, err
	}
	defer func() { _ = store.Close() }() // The query is complete before return.
	return store.HasPriorSuccess(context.Background(), key)
}
