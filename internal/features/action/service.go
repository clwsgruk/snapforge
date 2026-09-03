package action

import (
	"context"
	"errors"
	"fmt"
	"regexp"

	"github.com/clwsgruk/snapcrafters-monitor/internal/state"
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

// Mode controls whether Execute records intent or performs remote writes.
type Mode string

const (
	// DryRun records an action without performing its remote write.
	DryRun Mode = "dry-run"
	// WriteActions permits Execute to perform guarded remote writes.
	WriteActions Mode = "write-actions"
)

// GitHubWriter performs the GitHub API writes required by an action plan.
type GitHubWriter interface {
	Do(context.Context, string, string, any) error
}

// Result describes the durable record and process exit status of an action.
type Result struct {
	Record   map[string]any
	ExitCode int
}

// Execute validates plan, records its outcome, and optionally performs its write.
func Execute(ctx context.Context, plan map[string]any, stateDir string, mode Mode, github GitHubWriter) (Result, error) {
	if err := ctx.Err(); err != nil {
		return Result{}, err
	}
	if err := validateCommon(plan); err != nil {
		return Result{}, errors.Join(err, writeRejected(stateDir, plan, mode, err))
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
		return Result{}, errors.Join(err, writeRejected(stateDir, plan, mode, err))
	}
	observation, err := latestObservation(stateDir)
	if err != nil {
		return Result{}, errors.Join(fmt.Errorf("load current observation: %w", err), writeRejected(stateDir, plan, mode, err))
	}
	repo := text(plan["repo"])
	if !monitorsRepo(observation, repo) {
		err = errors.New("workflow action requires current tokenator-derived monitored-repo provenance")
		return Result{}, errors.Join(err, writeRejected(stateDir, plan, mode, err))
	}
	if plan["inventory_collected_at"] != observation["collected_at"] {
		err = errors.New("workflow action inventory timestamp does not match current observation")
		return Result{}, errors.Join(err, writeRejected(stateDir, plan, mode, err))
	}
	if !observationMatches(observation, plan) {
		err = errors.New("workflow action target is not present in the current observation")
		return Result{}, errors.Join(err, writeRejected(stateDir, plan, mode, err))
	}
	if text(plan["action"]) == "rerun" && !rerunBypassesBudget(plan) {
		canonical := fmt.Sprintf("workflow-rerun:%s:%s", repo, text(plan["run_id"]))
		store, stateErr := state.New(stateDir)
		if stateErr != nil {
			return Result{}, errors.Join(fmt.Errorf("open retry state: %w", stateErr), writeRejected(stateDir, plan, mode, stateErr))
		}
		runtimeState := map[string]any{}
		_, stateErr = store.LatestDocument(ctx, "runtime_state", &runtimeState)
		closeErr := store.Close()
		if stateErr != nil && !errors.Is(stateErr, state.ErrNoDocument) {
			return Result{}, errors.Join(fmt.Errorf("load retry state: %w", stateErr), closeErr, writeRejected(stateDir, plan, mode, stateErr))
		}
		if closeErr != nil {
			return Result{}, fmt.Errorf("close retry state: %w", closeErr)
		}
		if !retryBudgetAllows(runtimeState, canonical) {
			err = errors.New("workflow rerun retry budget is exhausted")
			return Result{}, errors.Join(err, writeRejected(stateDir, plan, mode, err))
		}
	}
	dedupe := text(plan["dedupe_key"])
	duplicate, err := priorSuccess(stateDir, dedupe)
	if err != nil {
		return Result{}, errors.Join(fmt.Errorf("load action history: %w", err), writeRejected(stateDir, plan, mode, err))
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
		record["error_code"] = "action_interrupted"
		if writeErr := writeRecord(stateDir, record); writeErr != nil {
			return Result{}, fmt.Errorf("record interrupted action: %v: %w", writeErr, err)
		}
		return Result{Record: record, ExitCode: 1}, err
	}
	if runErr != nil {
		record := baseRecord(plan, mode, "failed", "GitHub API request failed: "+sanitize(runErr.Error()), request.endpoint)
		record["error_code"] = "github_api_error"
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
