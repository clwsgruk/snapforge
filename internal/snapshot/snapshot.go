// Package snapshot defines the dashboard read model and retains aliases for
// the shared observation records used by collection and operation envelopes.
package snapshot

import (
	"errors"

	observationrecord "github.com/clwsgruk/snapforge/internal/observation"
)

// RepositorySource identifies the canonical monitored-repository inventory.
const RepositorySource = "snapcrafters/tokenator:tokenator.yaml"

// ErrNoSnapshot reports that no successful monitor cycle is available.
var ErrNoSnapshot = errors.New("no monitor snapshot is available")

// WorkflowRun is the repository observation's workflow-run record.
type WorkflowRun = observationrecord.WorkflowRun

// Workflow is the repository observation's workflow record.
type Workflow = observationrecord.Workflow

// Issue is the repository observation's testing-issue record.
type Issue = observationrecord.Issue

// PullRequest is the repository observation's pull-request record.
type PullRequest = observationrecord.PullRequest

// ConfigError is the repository observation's inventory configuration error.
type ConfigError = observationrecord.ConfigError

// Observation contains facts gathered during one collection run. The alias
// keeps the existing collection and dashboard API while letting operation
// envelopes carry exactly the same typed value without an import cycle.
type Observation = observationrecord.Observation

// Snapshot is the dashboard state assembled from a successful monitor cycle.
// CollectedAt is the latest observation timestamp in RFC3339 format.
type Snapshot struct {
	SchemaVersion         int           `json:"schema_version"`
	CollectedAt           string        `json:"collected_at"`
	RepositorySource      string        `json:"repository_source"`
	Repositories          []string      `json:"repositories"`
	FailedRuns            []WorkflowRun `json:"failed_runs"`
	InProgressRuns        []WorkflowRun `json:"in_progress_runs"`
	DisabledWorkflows     []Workflow    `json:"disabled_workflows"`
	WorkflowFilenameDrift []Workflow    `json:"workflow_filename_drift"`
	PullRequests          []PullRequest `json:"pull_requests"`
	TestingIssues         []Issue       `json:"testing_issues"`
	ConfigErrors          []ConfigError `json:"config_errors"`
}

// EmptySnapshot returns a versioned snapshot with non-nil collection fields.
func EmptySnapshot() Snapshot {
	return Snapshot{
		SchemaVersion:         3,
		RepositorySource:      RepositorySource,
		Repositories:          []string{},
		FailedRuns:            []WorkflowRun{},
		InProgressRuns:        []WorkflowRun{},
		DisabledWorkflows:     []Workflow{},
		WorkflowFilenameDrift: []Workflow{},
		PullRequests:          []PullRequest{},
		TestingIssues:         []Issue{},
		ConfigErrors:          []ConfigError{},
	}
}
