package branch

import (
	"encoding/json"
	"time"

	"github.com/clwsgruk/snapforge/internal/databranch"
	"github.com/clwsgruk/snapforge/internal/harness"
	"github.com/clwsgruk/snapforge/internal/operation"
	"github.com/clwsgruk/snapforge/internal/snapshot"
)

// Operation is one data-branch operation with its operator-facing status label.
type Operation struct {
	snapshot.Operation
	Label string `json:"label"`
}

// View extends the existing flattened dashboard API observations with the
// data-branch projection and transport health. MutationsEnabled is true only
// for a trusted, freshly verified snapshot; callers clear it for a stale cache.
type View struct {
	snapshot.Snapshot
	SnapshotSchemaVersion string                        `json:"snapshot_schema_version"`
	ApplicationVersion    string                        `json:"application_version"`
	GeneratedAt           time.Time                     `json:"snapshot_generated_at"`
	DataSHA               string                        `json:"data_sha"`
	ControllerRepository  string                        `json:"controller_repository"`
	Schedule              snapshot.Schedule             `json:"schedule"`
	ScanOverdue           bool                          `json:"scan_overdue"`
	LastScan              *snapshot.Scan                `json:"last_scan,omitempty"`
	LatestMeasurement     *snapshot.Measurement         `json:"latest_measurement,omitempty"`
	Coverage              []snapshot.RepositoryCoverage `json:"coverage"`
	Findings              []harness.Finding             `json:"findings"`
	ClassificationHistory []harness.Classification      `json:"classification_history"`
	Operations            []Operation                   `json:"operations"`
	PendingActions        []snapshot.PendingAction      `json:"pending_actions"`
	AllowedControls       []snapshot.Control            `json:"allowed_controls"`
	Configuration         map[string]json.RawMessage    `json:"configuration"`
	Audit                 []snapshot.AuditEntry         `json:"audit"`
	Summary               Summary                       `json:"summary"`
	Trusted               bool                          `json:"trusted"`
	TrustWarning          string                        `json:"trust_warning,omitempty"`
	Stale                 bool                          `json:"stale"`
	FetchError            string                        `json:"fetch_error,omitempty"`
	MutationsEnabled      bool                          `json:"mutations_enabled"`
	WritesEnabled         bool                          `json:"writes_enabled"`
	// Legacy fields remain empty so the existing shell can render this read model
	// without mistaking data-branch operations for DBOS executions.
	ActionItems []harness.ActionItem `json:"action_items"`
	Executions  []json.RawMessage    `json:"executions"`
	AuditLog    []json.RawMessage    `json:"audit_log"`
	Monitor     MonitorStatus        `json:"monitor"`
}

// Summary contains dashboard status counts and overall health.
type Summary struct {
	RepositoryCount  int    `json:"repository_count"`
	FailedCount      int    `json:"failed_count"`
	InProgressCount  int    `json:"in_progress_count"`
	NeedsReviewCount int    `json:"needs_review_count"`
	Health           string `json:"health"`
}

// MonitorStatus retains the existing shell field without inventing a local scheduler.
type MonitorStatus struct {
	Running bool `json:"running"`
}

func (s *Source) view(cached databranch.Revision) View {
	dashboard := cached.Dashboard
	observations := dashboard.Observations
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

	operations := make([]Operation, 0, len(dashboard.Operations))
	activeOperations := 0

	for _, item := range dashboard.Operations {
		item.Phases = list(item.Phases)
		item.Attempts = list(item.Attempts)
		item.Receipts = list(item.Receipts)
		item.Evidence = list(item.Evidence)

		for index := range item.Attempts {
			item.Attempts[index].Validations = list(item.Attempts[index].Validations)
			item.Attempts[index].Evidence = list(item.Attempts[index].Evidence)
		}

		operations = append(operations, Operation{Operation: item, Label: item.Label()})
		if item.Status == "running" || item.Status == "queued" || item.Status == "retrying" {
			activeOperations++
		}
	}

	pendingReviews := 0

	for _, item := range dashboard.PendingActions {
		if item.State == snapshot.ActionPending {
			pendingReviews++
		}
	}

	failedFindings := 0

	findingRepositories := make(map[string]bool)
	for _, finding := range dashboard.Findings {
		findingRepositories[finding.Repository] = true
		if finding.Status == harness.FindingOpen && finding.Kind == "failed-run" {
			failedFindings++
		}
	}

	controls := list(dashboard.AllowedControls)
	scanControl := false

	for index := range controls {
		controls[index].Enabled = controls[index].Enabled && cached.Trusted

		scanControl = scanControl || controls[index].Action == string(operation.ActionScan)
		if !controls[index].Enabled && controls[index].Reason == "" {
			controls[index].Reason = "Snapshot actions are unavailable at this revision"
		}
	}

	if !scanControl {
		controls = append(controls, snapshot.Control{Action: string(operation.ActionScan), Enabled: cached.Trusted})
	}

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

	var latestMeasurement *snapshot.Measurement

	if dashboard.LatestMeasurement != nil {
		measurement := *dashboard.LatestMeasurement
		latestMeasurement = &measurement
	}

	settings := dashboard.Settings
	if settings == nil {
		settings = map[string]json.RawMessage{}
	}

	health := "healthy"
	if len(observations.ConfigErrors) > 0 || len(observations.FailedRuns) > 0 || failedFindings > 0 {
		health = "attention"
	}

	if len(observations.ConfigErrors) > 0 || !cached.Trusted {
		health = "degraded"
	}

	return View{
		Snapshot: observations, SnapshotSchemaVersion: dashboard.SchemaVersion,
		ApplicationVersion: dashboard.ApplicationVersion, GeneratedAt: dashboard.GeneratedAt, DataSHA: cached.SHA,
		ControllerRepository: s.reader.Repository, Schedule: dashboard.Schedule, ScanOverdue: dashboard.ScanOverdue(s.now()), LastScan: lastScan,
		LatestMeasurement: latestMeasurement, Coverage: list(dashboard.Coverage), Findings: list(dashboard.Findings), ClassificationHistory: classifications,
		Operations: operations, PendingActions: list(dashboard.PendingActions), AllowedControls: controls,
		Configuration: settings, Audit: list(dashboard.Audit), Trusted: cached.Trusted, TrustWarning: cached.TrustWarning,
		MutationsEnabled: cached.Trusted, WritesEnabled: dashboard.WritesEnabled, ActionItems: []harness.ActionItem{},
		Executions: []json.RawMessage{}, AuditLog: []json.RawMessage{}, Monitor: MonitorStatus{Running: false},
		Summary: Summary{
			RepositoryCount:  max(len(observations.Repositories), len(findingRepositories)),
			FailedCount:      max(len(observations.FailedRuns), failedFindings),
			InProgressCount:  len(observations.InProgressRuns) + activeOperations,
			NeedsReviewCount: len(observations.ConfigErrors) + pendingReviews,
			Health:           health,
		},
	}
}

// list clones a snapshot list and normalises nil to empty, keeping every API
// array non-null and preventing view-only normalisation from mutating the cache.
func list[T any](items []T) []T {
	return append([]T{}, items...)
}
