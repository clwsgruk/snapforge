package dashboard

import (
	"slices"
	"time"

	"github.com/clwsgruk/snapforge/internal/databranch"
	"github.com/clwsgruk/snapforge/internal/observation"
	"github.com/clwsgruk/snapforge/internal/operation"
)

// Operation is one data-branch operation with its operator-facing status label.
type Operation struct {
	databranch.Operation
	PullRequestURL string        `json:"pull_request_url,omitempty"`
	Label          string        `json:"label"`
	AuditEvents    []actionEvent `json:"audit_events,omitempty"`
}

// View extends the existing flattened dashboard API observations with the
// data-branch projection and transport health. MutationsEnabled is true only
// for a trusted, freshly verified snapshot; callers clear it for a stale cache.
type View struct {
	events []actionEvent
	databranch.Snapshot
	CommentRecordedAt     map[string]time.Time            `json:"comment_recorded_at"`
	RequestedReruns       []RequestedRerun                `json:"requested_reruns"`
	SnapshotSchemaVersion string                          `json:"snapshot_schema_version"`
	ApplicationVersion    string                          `json:"application_version"`
	GeneratedAt           time.Time                       `json:"snapshot_generated_at"`
	DataSHA               string                          `json:"data_sha"`
	ControllerRepository  string                          `json:"controller_repository"`
	Schedule              databranch.Schedule             `json:"schedule"`
	ScanOverdue           bool                            `json:"scan_overdue"`
	LastScan              *databranch.Scan                `json:"last_scan,omitempty"`
	LatestMeasurement     *databranch.Measurement         `json:"latest_measurement,omitempty"`
	Coverage              []databranch.RepositoryCoverage `json:"coverage"`
	Findings              []observation.Finding           `json:"findings"`
	ClassificationHistory []observation.Classification    `json:"classification_history"`
	Operations            []Operation                     `json:"operations"`
	PendingActions        []databranch.PendingAction      `json:"pending_actions"`
	AllowedControls       []databranch.Control            `json:"allowed_controls"`
	Audit                 []databranch.AuditEntry         `json:"audit"`
	Summary               Summary                         `json:"summary"`
	Trusted               bool                            `json:"trusted"`
	TrustWarning          string                          `json:"trust_warning,omitempty"`
	Stale                 bool                            `json:"stale"`
	FetchError            string                          `json:"fetch_error,omitempty"`
	MutationsEnabled      bool                            `json:"mutations_enabled"`
	WritesEnabled         bool                            `json:"writes_enabled"`
}

// Summary contains dashboard status counts and overall health.
type Summary struct {
	RepositoryCount  int    `json:"repository_count"`
	FailedCount      int    `json:"failed_count"`
	InProgressCount  int    `json:"in_progress_count"`
	NeedsReviewCount int    `json:"needs_review_count"`
	Health           string `json:"health"`
}

func (s *Source) view(cached databranch.Revision) View {
	dashboard := cached.Dashboard
	observations := snapshotLists(dashboard.Observations)
	receipts := activityReceipts(cached)
	projectRepairPullRequests(&observations, dashboard, receipts.pulls)
	requestedReruns, rerunFindings := projectReruns(&observations, dashboard.Coverage, receipts.reruns)
	operations, activeOperations := projectOperations(dashboard, receipts)
	actions, pendingReviews := projectPendingActions(dashboard)
	failedFindings := 0

	findingRepositories := make(map[string]bool)
	for _, finding := range dashboard.Findings {
		findingRepositories[finding.Repository] = true
		if finding.Status == observation.FindingOpen && finding.Kind == "failed-run" && rerunFindings[finding.SourceURL] != finding.Repository {
			failedFindings++
		}
	}

	controls := projectControls(cached)

	classifications := list(dashboard.Classifications)
	for index := range classifications {
		classifications[index].Evidence = list(classifications[index].Evidence)
	}

	lastScan := dashboard.LastScan
	if lastScan != nil {
		scan := *lastScan
		scan.MissingRepositories = list(scan.MissingRepositories)
		lastScan = &scan
	}

	var latestMeasurement *databranch.Measurement

	if dashboard.LatestMeasurement != nil {
		measurement := *dashboard.LatestMeasurement
		latestMeasurement = &measurement
	}

	health := "healthy"
	if len(observations.ConfigErrors) > 0 || len(observations.FailedRuns) > 0 || failedFindings > 0 {
		health = "attention"
	}

	if len(observations.ConfigErrors) > 0 || !cached.Trusted {
		health = "degraded"
	}

	view := View{
		Snapshot: observations, RequestedReruns: requestedReruns, CommentRecordedAt: receipts.comments, SnapshotSchemaVersion: dashboard.SchemaVersion,
		ApplicationVersion: dashboard.ApplicationVersion, GeneratedAt: dashboard.GeneratedAt, DataSHA: cached.SHA,
		ControllerRepository: s.reader.Repository, Schedule: dashboard.Schedule, ScanOverdue: dashboard.ScanOverdue(s.now()), LastScan: lastScan,
		LatestMeasurement: latestMeasurement, Coverage: list(dashboard.Coverage), Findings: list(dashboard.Findings), ClassificationHistory: classifications,
		Operations: operations, PendingActions: actions, AllowedControls: controls,
		Audit: list(dashboard.Audit), Trusted: cached.Trusted, TrustWarning: cached.TrustWarning,
		MutationsEnabled: cached.Trusted, WritesEnabled: dashboard.WritesEnabled,
		Summary: Summary{
			RepositoryCount:  max(len(observations.Repositories), len(findingRepositories)),
			FailedCount:      max(len(observations.FailedRuns), failedFindings),
			InProgressCount:  len(observations.InProgressRuns) + len(requestedReruns) + activeOperations,
			NeedsReviewCount: len(observations.ConfigErrors) + pendingReviews,
			Health:           health,
		},
	}

	view.projectActionEvents()

	return view
}

// list clones a snapshot list and normalises nil to empty, keeping every API
// array non-null and preventing view-only normalisation from mutating the cache.
func list[T any](items []T) []T {
	return append([]T{}, items...)
}

func hasActiveWork(item databranch.Operation) bool {
	return item.Owner != nil || slices.ContainsFunc(item.Phases, func(phase databranch.Phase) bool {
		return phase.Status == databranch.PhaseQueued || phase.Status == databranch.PhaseInProgress
	})
}

func snapshotLists(observations databranch.Snapshot) databranch.Snapshot {
	observations.Repositories = list(observations.Repositories)
	observations.FailedRuns = list(observations.FailedRuns)
	observations.InProgressRuns = list(observations.InProgressRuns)
	observations.DisabledWorkflows = list(observations.DisabledWorkflows)
	observations.WorkflowFilenameDrift = list(observations.WorkflowFilenameDrift)
	observations.PullRequests = list(observations.PullRequests)
	observations.TestingIssues = list(observations.TestingIssues)
	observations.ConfigErrors = list(observations.ConfigErrors)

	for index := range observations.FailedRuns {
		observations.FailedRuns[index].PullRequests = list(observations.FailedRuns[index].PullRequests)
	}

	for index := range observations.InProgressRuns {
		observations.InProgressRuns[index].PullRequests = list(observations.InProgressRuns[index].PullRequests)
	}

	return observations
}

func projectOperations(dashboard databranch.Dashboard, receipts receiptTimes) ([]Operation, int) {
	operations := make([]Operation, 0, len(dashboard.Operations))
	activeOperations := 0

	for _, item := range dashboard.Operations {
		item.Phases = list(item.Phases)
		item.Attempts = list(item.Attempts)
		item.Receipts = list(item.Receipts)
		item.Evidence = list(item.Evidence)
		item.PublicEvidence = list(item.PublicEvidence)

		for index := range item.Attempts {
			item.Attempts[index].Validations = list(item.Attempts[index].Validations)
			item.Attempts[index].Evidence = list(item.Attempts[index].Evidence)
		}

		label := item.Label()
		if receipts.rerunOperations[item.ID] {
			label = "Rerun requested"
		}

		entry := Operation{Operation: item, Label: label}
		if pr, ok := receipts.pulls[item.ID]; ok && item.Kind == operation.KindRepair && pr.Repository == item.Subject.Repository {
			entry.PullRequestURL = pr.URL
		}

		operations = append(operations, entry)

		if item.Status == operation.StatusRunning || item.Status == operation.StatusPending && hasActiveWork(item) {
			activeOperations++
		}
	}

	return operations, activeOperations
}

func projectPendingActions(dashboard databranch.Dashboard) ([]databranch.PendingAction, int) {
	// Earlier publishers suggested cancelling every active run. Keep recorded
	// decisions accessible for reconciliation, but retire unacted-on suggestions.
	actions := slices.DeleteFunc(list(dashboard.PendingActions), func(item databranch.PendingAction) bool {
		return item.Kind == string(operation.ActionCancel) && item.State == databranch.ActionPending
	})
	offered := dashboard.OfferedBindings()
	pendingReviews := 0

	for _, item := range actions {
		if binding, ok := offered[item.ID]; ok && binding == item.BindingHash && item.State == databranch.ActionPending {
			pendingReviews++
		}
	}

	return actions, pendingReviews
}

func projectControls(cached databranch.Revision) []databranch.Control {
	controls := slices.DeleteFunc(list(cached.Dashboard.AllowedControls), func(control databranch.Control) bool {
		return control.Action == string(operation.ActionCancel)
	})
	scanControl := false

	for index := range controls {
		controls[index].Enabled = controls[index].Enabled && cached.Trusted

		scanControl = scanControl || controls[index].Action == string(operation.ActionScan)
		if !controls[index].Enabled && controls[index].Reason == "" {
			controls[index].Reason = "Snapshot actions are unavailable at this revision"
		}
	}

	if !scanControl {
		controls = append(controls, databranch.Control{Action: string(operation.ActionScan), Enabled: cached.Trusted})
	}

	return controls
}
