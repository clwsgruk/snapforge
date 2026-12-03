// Package databranch defines the published dashboard read model.
package databranch

import (
	"errors"

	"github.com/clwsgruk/snapforge/internal/observation"
)

// RepositorySource identifies the canonical monitored-repository inventory.
const RepositorySource = "snapcrafters/tokenator:tokenator.yaml"

// ErrNoSnapshot reports that no successful monitor cycle is available.
var ErrNoSnapshot = errors.New("no monitor snapshot is available")

// Snapshot is the dashboard state assembled from a successful monitor cycle.
// CollectedAt is the latest observation timestamp in RFC3339 format.
type Snapshot struct {
	SchemaVersion         int                       `json:"schema_version"`
	CollectedAt           string                    `json:"collected_at"`
	RepositorySource      string                    `json:"repository_source"`
	Repositories          []string                  `json:"repositories"`
	FailedRuns            []observation.WorkflowRun `json:"failed_runs"`
	InProgressRuns        []observation.WorkflowRun `json:"in_progress_runs"`
	DisabledWorkflows     []observation.Workflow    `json:"disabled_workflows"`
	WorkflowFilenameDrift []observation.Workflow    `json:"workflow_filename_drift"`
	PullRequests          []observation.PullRequest `json:"pull_requests"`
	TestingIssues         []observation.Issue       `json:"testing_issues"`
	ConfigErrors          []observation.ConfigError `json:"config_errors"`
}

// EmptySnapshot returns a versioned snapshot with non-nil collection fields.
func EmptySnapshot() Snapshot {
	return Snapshot{
		SchemaVersion:         3,
		RepositorySource:      RepositorySource,
		Repositories:          []string{},
		FailedRuns:            []observation.WorkflowRun{},
		InProgressRuns:        []observation.WorkflowRun{},
		DisabledWorkflows:     []observation.Workflow{},
		WorkflowFilenameDrift: []observation.Workflow{},
		PullRequests:          []observation.PullRequest{},
		TestingIssues:         []observation.Issue{},
		ConfigErrors:          []observation.ConfigError{},
	}
}
