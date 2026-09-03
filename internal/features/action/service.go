package action

import (
	"context"
	"errors"
	"fmt"
	"path/filepath"
	"regexp"
)

const repositorySource = "snapcrafters/tokenator:tokenator.yaml"

var (
	allowedActions = map[string]bool{
		"rerun": true, "enable-workflow": true, "comment-testing-issue": true,
		"notify": true, "dashboard-only": true, "remediation-pr-needed": true,
	}
	writeActions = map[string]bool{
		"rerun": true, "enable-workflow": true, "comment-testing-issue": true,
	}
	updateStepPattern = regexp.MustCompile(`^\s*update-script(?:\s*:|\s*$)`)
)

type Mode string

const (
	DryRun       Mode = "dry-run"
	WriteActions Mode = "write-actions"
)

type GitHubWriter interface {
	Do(context.Context, string, string, any) error
}

type Result struct {
	Record   map[string]any
	ExitCode int
}

func Execute(ctx context.Context, plan map[string]any, stateDir string, mode Mode, github GitHubWriter) (Result, error) {
	if err := ctx.Err(); err != nil {
		return Result{}, err
	}
	if err := validateCommon(plan); err != nil {
		writeRejected(stateDir, plan, mode, err)
		return Result{}, err
	}
	if mode == DryRun {
		record := baseRecord(plan, mode, "planned", "dry-run: GitHub write APIs not called", "")
		if err := writeRecord(stateDir, record); err != nil {
			return Result{}, err
		}
		return Result{Record: record}, nil
	}
	request, err := validateWriteAllowlist(plan)
	if err != nil {
		writeRejected(stateDir, plan, mode, err)
		return Result{}, err
	}
	observation, err := latestObservation(stateDir)
	if err != nil {
		writeRejected(stateDir, plan, mode, err)
		return Result{}, fmt.Errorf("load current observation: %w", err)
	}
	repo, _ := requiredString(plan, "repo")
	if !monitorsRepo(observation, repo) {
		err = errors.New("workflow action requires current tokenator-derived monitored-repo provenance")
		writeRejected(stateDir, plan, mode, err)
		return Result{}, err
	}
	if plan["inventory_collected_at"] != observation["collected_at"] {
		err = errors.New("workflow action inventory timestamp does not match current observation")
		writeRejected(stateDir, plan, mode, err)
		return Result{}, err
	}
	if !observationMatches(observation, plan) {
		err = errors.New("workflow action target is not present in the current observation")
		writeRejected(stateDir, plan, mode, err)
		return Result{}, err
	}
	if text(plan["action"]) == "rerun" && !rerunBypassesBudget(plan) {
		canonical := fmt.Sprintf("workflow-rerun:%s:%s", repo, text(plan["run_id"]))
		state, stateErr := readOptionalObject(filepath.Join(stateDir, "state.json"))
		if stateErr != nil {
			writeRejected(stateDir, plan, mode, stateErr)
			return Result{}, fmt.Errorf("load retry state: %w", stateErr)
		}
		if !retryBudgetAllows(state, canonical) {
			err = errors.New("workflow rerun retry budget is exhausted")
			writeRejected(stateDir, plan, mode, err)
			return Result{}, err
		}
	}
	dedupe, _ := requiredString(plan, "dedupe_key")
	duplicate, err := priorSuccess(stateDir, dedupe)
	if err != nil {
		writeRejected(stateDir, plan, mode, err)
		return Result{}, fmt.Errorf("load action history: %w", err)
	}
	if duplicate {
		record := baseRecord(plan, mode, "skipped-duplicate", "dedupe key already succeeded", request.endpoint)
		if err := writeRecord(stateDir, record); err != nil {
			return Result{}, err
		}
		return Result{Record: record}, nil
	}
	if github == nil {
		return Result{}, errors.New("GitHub writer is required in write-actions mode")
	}
	runErr := github.Do(ctx, request.method, request.endpoint, request.body)
	if err := ctx.Err(); err != nil {
		record := baseRecord(plan, mode, "indeterminate", "GitHub workflow action was interrupted; remote outcome requires verification", request.endpoint)
		if writeErr := writeRecord(stateDir, record); writeErr != nil {
			return Result{}, fmt.Errorf("record interrupted action: %v: %w", writeErr, err)
		}
		return Result{Record: record, ExitCode: 1}, err
	}
	if runErr != nil {
		record := baseRecord(plan, mode, "failed", "GitHub API request failed: "+sanitize(runErr.Error()), request.endpoint)
		if err := writeRecord(stateDir, record); err != nil {
			return Result{}, err
		}
		return Result{Record: record, ExitCode: 1}, nil
	}
	record := baseRecord(plan, mode, "succeeded", "GitHub workflow action succeeded", request.endpoint)
	if err := writeRecord(stateDir, record); err != nil {
		return Result{}, err
	}
	return Result{Record: record}, nil
}
