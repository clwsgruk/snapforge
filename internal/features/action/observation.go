// Package action validates, executes, and records guarded monitor actions.
package action

import (
	"errors"
	"os"
	"path/filepath"
	"sort"
	"strings"
	"time"

	"github.com/clwsgruk/snapcrafters-monitor/internal/failure"
)

func latestObservation(stateDir string) (map[string]any, error) {
	directory := filepath.Join(stateDir, "observations")
	entries, err := os.ReadDir(directory)
	if errors.Is(err, os.ErrNotExist) {
		return map[string]any{}, nil
	}
	if err != nil {
		return nil, err
	}
	type candidate struct {
		path string
		mod  time.Time
		name string
	}
	var candidates []candidate
	for _, entry := range entries {
		if entry.IsDir() || !strings.HasPrefix(entry.Name(), "observation-") || !strings.HasSuffix(entry.Name(), ".json") {
			continue
		}
		info, err := entry.Info()
		if err == nil {
			candidates = append(candidates, candidate{filepath.Join(directory, entry.Name()), info.ModTime(), entry.Name()})
		}
	}
	sort.Slice(candidates, func(i, j int) bool {
		if candidates[i].mod.Equal(candidates[j].mod) {
			return candidates[i].name < candidates[j].name
		}
		return candidates[i].mod.Before(candidates[j].mod)
	})
	if len(candidates) == 0 {
		return map[string]any{}, nil
	}
	return readOptionalObject(candidates[len(candidates)-1].path)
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
	state, err := readOptionalObject(filepath.Join(stateDir, "state.json"))
	if err != nil {
		return false, err
	}
	for _, value := range anyList(state["actions"]) {
		item, ok := value.(map[string]any)
		if ok && text(item["dedupe_key"]) == key && blocksDuplicate(item["status"]) {
			return true, nil
		}
	}
	entries, err := os.ReadDir(filepath.Join(stateDir, "actions"))
	if errors.Is(err, os.ErrNotExist) {
		return false, nil
	}
	if err != nil {
		return false, err
	}
	for _, entry := range entries {
		if !entry.IsDir() && strings.HasSuffix(entry.Name(), ".json") {
			record, readErr := readOptionalObject(filepath.Join(stateDir, "actions", entry.Name()))
			if readErr != nil {
				return false, readErr
			}
			if text(record["dedupe_key"]) == key && blocksDuplicate(record["status"]) {
				return true, nil
			}
		}
	}
	return false, nil
}

func blocksDuplicate(status any) bool {
	return text(status) == "succeeded" || text(status) == "indeterminate"
}
