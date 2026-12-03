package ledger

import (
	"encoding/json"
	"slices"
	"time"

	"github.com/clwsgruk/snapforge/internal/databranch"
	"github.com/clwsgruk/snapforge/internal/observation"
)

func (r *reduction) normalizeDashboard() {
	dashboard := &r.state.Dashboard
	r.normalizeObservations()

	slices.SortFunc(dashboard.Coverage, func(left, right databranch.RepositoryCoverage) int {
		return compareString(left.Repository, right.Repository)
	})
	slices.SortFunc(dashboard.Findings, func(left, right observation.Finding) int { return compareString(left.ID, right.ID) })
	slices.SortFunc(dashboard.Classifications, func(left, right observation.Classification) int {
		if compared := left.CreatedAt.Compare(right.CreatedAt); compared != 0 {
			return compared
		}

		return compareString(left.ID, right.ID)
	})
	slices.SortFunc(dashboard.Operations, func(left, right databranch.Operation) int { return compareString(left.ID, right.ID) })

	for index := range dashboard.Operations {
		phases := dashboard.Operations[index].Phases
		slices.SortFunc(phases, func(left, right databranch.Phase) int {
			if left.Run.ID != right.Run.ID {
				return compareInt64(left.Run.ID, right.Run.ID)
			}

			if left.Run.Attempt != right.Run.Attempt {
				return left.Run.Attempt - right.Run.Attempt
			}

			if compared := compareString(left.Job, right.Job); compared != 0 {
				return compared
			}

			return compareString(left.Step, right.Step)
		})
		slices.SortFunc(dashboard.Operations[index].Attempts, func(left, right databranch.Attempt) int {
			return left.Iteration - right.Iteration
		})
	}

	slices.SortFunc(dashboard.Quarantined, func(left, right databranch.QuarantineEntry) int {
		if compared := left.RecordedAt.Compare(right.RecordedAt); compared != 0 {
			return compared
		}

		if left.ArtifactID != right.ArtifactID {
			return compareInt64(left.ArtifactID, right.ArtifactID)
		}

		return compareString(left.EventID, right.EventID)
	})

	if len(dashboard.Quarantined) > MaxRecentAudit {
		dashboard.Quarantined = slices.Clone(dashboard.Quarantined[len(dashboard.Quarantined)-MaxRecentAudit:])
	}

	slices.SortFunc(dashboard.Audit, func(left, right databranch.AuditEntry) int {
		if compared := left.RecordedAt.Compare(right.RecordedAt); compared != 0 {
			return compared
		}

		return compareString(left.EventID, right.EventID)
	})

	if len(dashboard.Audit) > MaxRecentAudit {
		dashboard.Audit = slices.Clone(dashboard.Audit[len(dashboard.Audit)-MaxRecentAudit:])
	}

	if dashboard.Settings == nil {
		dashboard.Settings = make(map[string]json.RawMessage)
	}

	if dashboard.Quarantined == nil {
		dashboard.Quarantined = []databranch.QuarantineEntry{}
	}

	if dashboard.Coverage == nil {
		dashboard.Coverage = []databranch.RepositoryCoverage{}
	}

	if dashboard.Findings == nil {
		dashboard.Findings = []observation.Finding{}
	}

	if dashboard.Classifications == nil {
		dashboard.Classifications = []observation.Classification{}
	}

	if dashboard.Operations == nil {
		dashboard.Operations = []databranch.Operation{}
	}

	if dashboard.PendingActions == nil {
		dashboard.PendingActions = []databranch.PendingAction{}
	}

	if dashboard.AllowedControls == nil {
		dashboard.AllowedControls = []databranch.Control{}
	}
}

func (r *reduction) normalizeObservations() {
	observations := &r.state.Dashboard.Observations
	if observations.SchemaVersion == 0 {
		observations.SchemaVersion = 3
	}

	observations.Repositories = unionStrings(observations.Repositories)

	latest := time.Time{}
	for _, entry := range r.state.Dashboard.Coverage {
		if entry.CollectedAt.After(latest) {
			latest = entry.CollectedAt
		}
	}

	if latest.IsZero() {
		observations.CollectedAt = ""
	} else {
		observations.CollectedAt = latest.UTC().Format(time.RFC3339)
	}

	slices.SortFunc(observations.FailedRuns, compareWorkflowRuns)
	slices.SortFunc(observations.InProgressRuns, compareWorkflowRuns)
	slices.SortFunc(observations.DisabledWorkflows, compareWorkflows)
	slices.SortFunc(observations.WorkflowFilenameDrift, compareWorkflows)
	slices.SortFunc(observations.PullRequests, func(left, right observation.PullRequest) int {
		if compared := compareString(left.Repository, right.Repository); compared != 0 {
			return compared
		}

		return left.Number - right.Number
	})
	slices.SortFunc(observations.TestingIssues, func(left, right observation.Issue) int {
		if compared := compareString(left.Repository, right.Repository); compared != 0 {
			return compared
		}

		return left.Number - right.Number
	})
	slices.SortFunc(observations.ConfigErrors, func(left, right observation.ConfigError) int {
		if compared := compareString(left.Scope, right.Scope); compared != 0 {
			return compared
		}

		if compared := compareString(left.Source, right.Source); compared != 0 {
			return compared
		}

		return compareString(left.Message, right.Message)
	})
}

func compareWorkflowRuns(left, right observation.WorkflowRun) int {
	if compared := compareString(left.Repository, right.Repository); compared != 0 {
		return compared
	}

	if left.ID != right.ID {
		return compareInt64(left.ID, right.ID)
	}

	return left.Attempt - right.Attempt
}

func compareWorkflows(left, right observation.Workflow) int {
	if compared := compareString(left.Repository, right.Repository); compared != 0 {
		return compared
	}

	return compareString(left.Path, right.Path)
}

func compareInt64(left, right int64) int {
	switch {
	case left < right:
		return -1
	case left > right:
		return 1
	default:
		return 0
	}
}
