package scan

import (
	"context"
	"time"

	"github.com/clwsgruk/snapforge/internal/databranch"
)

// observeRepository collects facts and failed-job evidence at one repository timestamp.
func (s *Service) observeRepository(ctx context.Context, options Options, name string) (map[string]any, time.Time, error) {
	capturedAt := s.now().UTC()
	collectedAt := capturedAt.Truncate(time.Second).Format(time.RFC3339)
	errorsFound := []any{}

	facts, err := s.collectRepository(ctx, name, options, collectedAt, &errorsFound)
	if err != nil {
		return nil, capturedAt, err
	}

	fullName := "snapcrafters/" + name

	observation := map[string]any{
		"schema_version": 3, "collected_at": collectedAt, "dry_run": false,
		"repository_source": databranch.RepositorySource, "repository": fullName,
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

		s.observeFYI(ctx, fullName, "issue", facts.issues, capturedAt)
		s.observeFYI(ctx, fullName, "pull-request", facts.pullRequests, capturedAt)
	}

	observation["collector_errors"] = errorsFound

	return observation, capturedAt, nil
}
