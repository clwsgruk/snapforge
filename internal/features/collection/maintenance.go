package collection

import (
	"context"
	"crypto/sha256"
	"encoding/hex"
	"encoding/json"
	"errors"
	"fmt"
	"strings"
	"time"

	"github.com/clwsgruk/snapcrafters-monitor/internal/snapshot"
	"github.com/clwsgruk/snapcrafters-monitor/internal/state"
)

// DiscoverRepositories reads and validates the Tokenator repository inventory.
// It performs no per-repository scans.
func (s *Service) DiscoverRepositories(ctx context.Context, options Options) ([]string, error) {
	errorsFound := []any{}
	collectedAt := s.now().UTC().Truncate(time.Second).Format(time.RFC3339)
	contents, ok := s.loadTokenator(ctx, options, collectedAt, &errorsFound)
	if err := ctx.Err(); err != nil {
		return nil, err
	}
	if !ok {
		return nil, errors.New("fetch Tokenator repository inventory")
	}
	config, parseErrors := parseTokenatorConfig(contents)
	repositories := tokenatorRepositoryNames(config)
	if configErrors := makeConfigErrors(options, true, parseErrors, repositories); len(configErrors) > 0 {
		return nil, fmt.Errorf("tokenator repository inventory has %d configuration errors", len(configErrors))
	}
	store, err := state.New(options.StateDir)
	if err != nil {
		return nil, fmt.Errorf("open state store for repository inventory: %w", err)
	}
	defer func() { _ = store.Close() }() // The inventory is committed before return.
	if _, err := store.SaveDocument(ctx, "repository_inventory", "current", map[string]any{
		"collected_at": collectedAt, "repositories": repositories,
	}); err != nil {
		return nil, fmt.Errorf("save repository inventory: %w", err)
	}
	return repositories, nil
}

// CollectRepository gathers and persists one observation concerning exactly one repository.
func (s *Service) CollectRepository(ctx context.Context, options Options, repository string) (string, error) {
	name := strings.TrimPrefix(strings.TrimSpace(repository), "snapcrafters/")
	if name == "" || strings.Contains(name, "/") {
		return "", fmt.Errorf("invalid Snapcrafters repository %q", repository)
	}
	store, err := state.New(options.StateDir)
	if err != nil {
		return "", fmt.Errorf("open state store: %w", err)
	}
	defer func() { _ = store.Close() }() // The observation is committed before return.
	capturedAt := s.now().UTC()
	collectedAt := capturedAt.Truncate(time.Second).Format(time.RFC3339)
	errorsFound := []any{}
	facts, err := s.collectRepository(ctx, name, options, collectedAt, &errorsFound)
	if err != nil {
		return "", err
	}
	fullName := "snapcrafters/" + name
	observation := map[string]any{
		"schema_version": 3, "collected_at": collectedAt, "dry_run": options.DryRun,
		"repository_source": snapshot.RepositorySource, "repository": fullName,
		"repositories": []string{}, "workflows": []any{}, "workflow_filename_drift": []any{},
		"testing_issues": []any{}, "open_pull_requests": []any{}, "failed_runs": []any{}, "in_progress_runs": []any{},
		"collector_errors": errorsFound,
	}
	if facts != nil {
		observation["repositories"] = []string{name}
		observation["workflows"], observation["workflow_filename_drift"] = facts.workflows, facts.drifts
		observation["testing_issues"], observation["open_pull_requests"] = facts.issues, facts.pullRequests
		observation["failed_runs"], observation["in_progress_runs"] = facts.failedRuns, facts.inProgressRuns
		for _, value := range facts.failedRuns {
			run, _ := value.(map[string]any)
			run["details"] = s.failedDetail(ctx, run, options, collectedAt, &errorsFound)
		}
	}
	observation["collector_errors"] = errorsFound
	fingerprintData, err := json.Marshal(observation)
	if err != nil {
		return "", fmt.Errorf("encode repository observation fingerprint: %w", err)
	}
	hash := sha256.Sum256(fingerprintData)
	observation["material_fingerprint"] = hex.EncodeToString(hash[:])
	reference, err := store.CreateDocument(ctx, "repository_observation", fullName+":"+capturedAt.Format("20060102T150405.000000000Z"), observation)
	if err != nil {
		return "", fmt.Errorf("save repository observation: %w", err)
	}
	if err := store.CacheDocument(ctx, "repository-observation", name, reference); err != nil {
		return "", fmt.Errorf("publish latest repository observation: %w", err)
	}
	return reference, nil
}
