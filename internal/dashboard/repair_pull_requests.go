package dashboard

import (
	"time"

	"github.com/clwsgruk/snapforge/internal/databranch"
	"github.com/clwsgruk/snapforge/internal/observation"
	"github.com/clwsgruk/snapforge/internal/operation"
)

// Bridge the time between a confirmed PR and the next observation of its
// repository. A later scan can change the title, mark it draft or see it closed.
func projectRepairPullRequests(snapshot *databranch.Snapshot, dashboard databranch.Dashboard, pulls map[string]operation.EffectReceipt) {
	if len(pulls) == 0 {
		return
	}

	collected := make(map[string]time.Time)
	for _, entry := range dashboard.Coverage {
		collected[entry.Repository] = entry.CollectedAt
	}

	seen := make(map[string]bool)
	for _, pull := range snapshot.PullRequests {
		seen[pull.URL] = true
	}

	for _, action := range dashboard.PendingActions {
		pr, ok := pulls[action.OperationID]
		if !ok || action.Repository != pr.Repository || action.Kind != "proposal-approval" || seen[pr.URL] {
			continue
		}

		if !pr.RecordedAt.After(collected[pr.Repository]) {
			continue
		}

		seen[pr.URL] = true
		snapshot.PullRequests = append(snapshot.PullRequests, observation.PullRequest{
			Repository: pr.Repository, Number: pr.Number, URL: pr.URL, Title: action.Summary,
			UpdatedAt: pr.RecordedAt.UTC().Format(time.RFC3339),
		})
	}
}
