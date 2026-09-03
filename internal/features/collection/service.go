package collection

import (
	"context"
	"crypto/sha256"
	"encoding/hex"
	"encoding/json"
	"fmt"
	"os"
	"path/filepath"
	"time"

	"github.com/clwsgruk/snapcrafters-monitor/internal/snapshot"
	"golang.org/x/sync/errgroup"
)

type Options struct {
	StateDir                string
	TokenatorRepository     string
	TokenatorPath           string
	FailedLogLines          int
	FailedAnnotationLimit   int
	RunsPerRepository       int
	WorkflowRunsPerWorkflow int
	RepositoryConcurrency   int
	DryRun                  bool
}

type Gateway interface {
	Get(context.Context, string, any) error
	FailedRunLog(context.Context, string, string, string) (stdout, stderr string, exitCode int, err error)
}

type Service struct {
	github Gateway
	now    func() time.Time
}

func New(github Gateway) *Service { return &Service{github: github, now: time.Now} }

func (service *Service) Collect(ctx context.Context, options Options) (string, error) {
	if err := ctx.Err(); err != nil {
		return "", err
	}
	if err := os.MkdirAll(filepath.Join(options.StateDir, "observations"), 0o750); err != nil {
		return "", err
	}
	if err := os.MkdirAll(filepath.Join(options.StateDir, "logs"), 0o750); err != nil {
		return "", err
	}
	capturedAt := service.now().UTC()
	now := capturedAt.Truncate(time.Second)
	collectedAt := now.Format(time.RFC3339)
	errorsFound := []any{}
	tokenatorText, fetchOK := service.loadTokenator(ctx, options, collectedAt, &errorsFound)
	if err := ctx.Err(); err != nil {
		return "", err
	}
	tokenatorConfig, parseErrors := ParseTokenatorConfig(tokenatorText)
	repositories := ParseTokenatorRepositories(tokenatorText)
	configErrors := makeConfigErrors(options, fetchOK, parseErrors, repositories)
	for _, item := range configErrors {
		if item["scope"] != "fetch" {
			errorsFound = append(errorsFound, collectorError(collectedAt, "tokenator-config", text(item["message"]), ""))
		}
	}

	workflows, drifts, issues, pullRequests := []any{}, []any{}, []any{}, []any{}
	failedRuns, inProgressRuns, failedDetails := []any{}, []any{}, []any{}
	activeRepositories := []string{}
	issueScans, pullRequestScans, runScans := map[string]bool{}, map[string]bool{}, map[string]bool{}
	type repositoryResult struct {
		facts  *repositoryFacts
		errors []any
	}
	results := make([]repositoryResult, len(repositories))
	group, groupContext := errgroup.WithContext(ctx)
	concurrency := options.RepositoryConcurrency
	if concurrency <= 0 {
		concurrency = 4
	}
	group.SetLimit(concurrency)
	for index, repository := range repositories {
		group.Go(func() error {
			localErrors := []any{}
			facts := service.collectRepository(groupContext, repository, options, collectedAt, &localErrors)
			results[index] = repositoryResult{facts: facts, errors: localErrors}
			return groupContext.Err()
		})
	}
	if err := group.Wait(); err != nil {
		return "", err
	}
	for index, repository := range repositories {
		result := results[index]
		errorsFound = append(errorsFound, result.errors...)
		facts := result.facts
		if facts == nil {
			continue
		}
		activeRepositories = append(activeRepositories, repository)
		workflows = append(workflows, facts.workflows...)
		drifts = append(drifts, facts.drifts...)
		issues = append(issues, facts.issues...)
		pullRequests = append(pullRequests, facts.pullRequests...)
		failedRuns = append(failedRuns, facts.failedRuns...)
		inProgressRuns = append(inProgressRuns, facts.inProgressRuns...)
		fullName := "snapcrafters/" + repository
		issueScans[fullName], pullRequestScans[fullName], runScans[fullName] = facts.issuesScanned, facts.pullRequestsScanned, facts.runsScanned
	}
	for _, value := range failedRuns {
		if err := ctx.Err(); err != nil {
			return "", err
		}
		run, _ := value.(map[string]any)
		detail := service.failedDetail(ctx, run, options, collectedAt, &errorsFound)
		run["details"] = detail
		failedDetails = append(failedDetails, detail)
	}

	inventoryPath := filepath.Join(options.StateDir, "inventory.json")
	inventory, err := readOptionalObject(inventoryPath)
	if err != nil {
		return "", fmt.Errorf("load inventory: %w", err)
	}
	if len(inventory) == 0 {
		inventory = map[string]any{"schema_version": 1, "testing_issues": map[string]any{}, "open_pull_requests": map[string]any{}, "failed_runs": map[string]any{}, "config_errors": map[string]any{}}
	}
	touchInventory(inventory, "testing_issues", issues, func(item map[string]any) string {
		return fmt.Sprintf("testing-issue:%s:%s", text(item["repo"]), text(item["number"]))
	}, collectedAt, issueScans, false)
	touchInventory(inventory, "open_pull_requests", pullRequests, func(item map[string]any) string {
		return fmt.Sprintf("open-pr:%s:%s", text(item["repo"]), text(item["number"]))
	}, collectedAt, pullRequestScans, false)
	touchInventory(inventory, "failed_runs", failedRuns, func(item map[string]any) string {
		return fmt.Sprintf("failed-run:%s:%s", text(item["repo"]), text(item["workflow_kind"]))
	}, collectedAt, runScans, true)
	failedBucket, _ := inventory["failed_runs"].(map[string]any)
	for _, value := range failedRuns {
		item := value.(map[string]any)
		entry, _ := failedBucket[fmt.Sprintf("failed-run:%s:%s", text(item["repo"]), text(item["workflow_kind"]))].(map[string]any)
		if first := text(entry["first_seen_at"]); first != "" {
			item["first_observed_at"] = first
		}
	}
	configScans := map[string]bool{}
	if fetchOK {
		configScans[options.TokenatorRepository] = true
	}
	touchInventory(inventory, "config_errors", mapsToAny(configErrors), func(item map[string]any) string {
		message := text(item["message"])
		if len(message) > 80 {
			message = message[:80]
		}
		return fmt.Sprintf("config-error:%s:%s", text(item["scope"]), message)
	}, collectedAt, configScans, false)
	inventory["updated_at"] = collectedAt
	if err := writeJSON(inventoryPath, inventory); err != nil {
		return "", err
	}

	observation := map[string]any{
		"schema_version": 2, "collected_at": collectedAt, "dry_run": options.DryRun,
		"repository_source":       snapshot.RepositorySource,
		"workflow_roles_in_scope": []string{"update", "release-to-candidate", "promote-to-stable", "pull-request"},
		"repositories":            activeRepositories, "tokenator_repositories": repositories,
		"tokenator_config": tokenatorConfig, "config_errors": configErrors,
		"scanned_repositories": map[string]any{
			"testing_issues": trueKeys(issueScans), "open_pull_requests": trueKeys(pullRequestScans),
			"failed_runs": trueKeys(runScans), "in_progress_runs": trueKeys(runScans),
		},
		"workflows": workflows, "workflow_filename_drift": drifts, "testing_issues": issues,
		"open_pull_requests": pullRequests, "failed_runs": failedRuns, "in_progress_runs": inProgressRuns,
		"failed_run_details": failedDetails, "collector_errors": errorsFound, "inventory_path": inventoryPath,
	}
	fingerprintData, _ := json.Marshal(observation)
	hash := sha256.Sum256(fingerprintData)
	observation["material_fingerprint"] = hex.EncodeToString(hash[:])
	if err := ctx.Err(); err != nil {
		return "", err
	}
	observationPath := filepath.Join(options.StateDir, "observations", "observation-"+capturedAt.Format("20060102T150405.000000000Z")+".json")
	if err := writeJSON(observationPath, observation); err != nil {
		return "", err
	}
	return observationPath, nil
}
