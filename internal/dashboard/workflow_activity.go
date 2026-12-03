package dashboard

import (
	"slices"
	"strings"
	"time"

	"github.com/clwsgruk/snapforge/internal/databranch"
	"github.com/clwsgruk/snapforge/internal/observation"
)

// RequestedRerun pairs the original failed attempt with its rerun receipt time.
type RequestedRerun struct {
	observation.WorkflowRun
	RerunRequestedAt time.Time `json:"rerun_requested_at"`
}

// projectReruns adjusts the display copy only. Coverage belongs to each repository,
// so a partial scan elsewhere cannot supersede a receipt.
func projectReruns(snapshot *databranch.Snapshot, coverage []databranch.RepositoryCoverage, receipts map[string]time.Time) ([]RequestedRerun, map[string]string) {
	requested := []RequestedRerun{}
	moved := make(map[string]string)

	if len(receipts) == 0 {
		return requested, moved
	}

	collected := make(map[string]time.Time)
	for _, entry := range coverage {
		collected[entry.Repository] = entry.CollectedAt
	}

	failed := make([]observation.WorkflowRun, 0, len(snapshot.FailedRuns))
	for _, run := range snapshot.FailedRuns {
		attempt := run.AttemptURL()
		recorded := receipts[attempt]
		observed := collected[run.Repository]

		if observed.IsZero() || !recorded.After(observed) {
			failed = append(failed, run)

			continue
		}

		moved[attempt] = run.Repository
		// Older findings link to the run as a whole for a first-attempt failure.
		moved[strings.TrimSuffix(attempt, "/attempts/1")] = run.Repository
		if !hasActiveRerun(snapshot.InProgressRuns, run) {
			requested = append(requested, RequestedRerun{WorkflowRun: run, RerunRequestedAt: recorded})
		}
	}

	snapshot.FailedRuns = failed

	return requested, moved
}

func hasActiveRerun(active []observation.WorkflowRun, failed observation.WorkflowRun) bool {
	return slices.ContainsFunc(active, func(run observation.WorkflowRun) bool {
		return run.Repository == failed.Repository && run.ID == failed.ID && run.Attempt > failed.Attempt
	})
}
