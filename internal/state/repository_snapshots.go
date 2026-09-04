package state

import (
	"context"
	"errors"
	"fmt"
	"sort"

	"github.com/clwsgruk/snapcrafters-monitor/internal/snapshot"
)

type repositoryObservation struct {
	snapshot.Observation
	CollectorErrors []snapshot.ConfigError `json:"collector_errors"`
}

type repositoryInventory struct {
	Repositories []string `json:"repositories"`
}

// LatestSnapshot builds dashboard state from the latest repository observations.
func (s *Store) LatestSnapshot(ctx context.Context) (snapshot.Snapshot, error) {
	var inventory repositoryInventory
	if _, err := s.LatestDocument(ctx, "repository_inventory", &inventory); errors.Is(err, ErrNoDocument) {
		return snapshot.Snapshot{}, snapshot.ErrNoSnapshot
	} else if err != nil {
		return snapshot.Snapshot{}, fmt.Errorf("read repository inventory: %w", err)
	}
	monitored := make(map[string]bool, len(inventory.Repositories))
	for _, repository := range inventory.Repositories {
		monitored[repository] = true
	}
	rows, err := s.db.QueryContext(ctx, `SELECT c.cache_key, d.payload
		FROM cache_entries c JOIN documents d ON d.id=c.document_id
		WHERE c.namespace='repository-observation' ORDER BY c.cache_key`)
	if err != nil {
		return snapshot.Snapshot{}, fmt.Errorf("read latest repository observations: %w", err)
	}
	defer func() { _ = rows.Close() }() // All observations are decoded before return.

	result := snapshot.EmptySnapshot()
	result.Repositories = append(result.Repositories, inventory.Repositories...)
	for rows.Next() {
		var repository string
		var observation repositoryObservation
		if err := rows.Scan(&repository, newJSONScanner(&observation)); err != nil {
			return snapshot.Snapshot{}, fmt.Errorf("decode latest repository observation: %w", err)
		}
		if !monitored[repository] {
			continue
		}
		if observation.CollectedAt > result.CollectedAt {
			result.CollectedAt = observation.CollectedAt
		}
		result.FailedRuns = append(result.FailedRuns, observation.FailedRuns...)
		result.InProgressRuns = append(result.InProgressRuns, observation.InProgressRuns...)
		result.WorkflowFilenameDrift = append(result.WorkflowFilenameDrift, observation.WorkflowFilenameDrift...)
		result.PullRequests = append(result.PullRequests, observation.PullRequests...)
		result.TestingIssues = append(result.TestingIssues, observation.TestingIssues...)
		result.ConfigErrors = append(result.ConfigErrors, observation.ConfigErrors...)
		result.ConfigErrors = append(result.ConfigErrors, observation.CollectorErrors...)
		for _, workflow := range observation.Workflows {
			if len(workflow.State) >= len("disabled") && workflow.State[:len("disabled")] == "disabled" {
				result.DisabledWorkflows = append(result.DisabledWorkflows, workflow)
			}
		}
	}
	if err := rows.Err(); err != nil {
		return snapshot.Snapshot{}, fmt.Errorf("iterate latest repository observations: %w", err)
	}
	sort.Strings(result.Repositories)
	return result, nil
}
