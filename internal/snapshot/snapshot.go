package snapshot

import (
	"errors"
	"time"
)

const RepositorySource = "snapcrafters/tokenator:tokenator.yaml"

var ErrNoSnapshot = errors.New("no monitor snapshot is available")

type WorkflowRun struct {
	Repository   string `json:"repo"`
	ID           int64  `json:"id"`
	WorkflowID   int64  `json:"workflow_id,omitempty"`
	Name         string `json:"name"`
	DisplayTitle string `json:"display_title,omitempty"`
	Path         string `json:"path,omitempty"`
	Role         string `json:"role"`
	Status       string `json:"status,omitempty"`
	Conclusion   string `json:"conclusion,omitempty"`
	Attempt      int    `json:"run_attempt,omitempty"`
	CreatedAt    string `json:"created_at,omitempty"`
	UpdatedAt    string `json:"updated_at,omitempty"`
	URL          string `json:"html_url,omitempty"`
	Event        string `json:"event,omitempty"`
	HeadBranch   string `json:"head_branch,omitempty"`
	HeadSHA      string `json:"head_sha,omitempty"`
	WorkflowKind string `json:"workflow_kind,omitempty"`
	PullRequests []struct {
		Number int `json:"number"`
	} `json:"pull_requests,omitempty"`
	FirstObservedAt string `json:"first_observed_at,omitempty"`
	FirstFailedAt   string `json:"first_failed_at,omitempty"`
	FailureStreak   int    `json:"failure_streak,omitempty"`
}

type Workflow struct {
	Repository   string `json:"repo"`
	ID           int64  `json:"id,omitempty"`
	Name         string `json:"name"`
	Path         string `json:"path"`
	ExpectedPath string `json:"expected_path,omitempty"`
	Role         string `json:"role,omitempty"`
	State        string `json:"state"`
	URL          string `json:"html_url,omitempty"`
}

type Issue struct {
	Repository string `json:"repo"`
	Number     int    `json:"number"`
	Title      string `json:"title"`
	URL        string `json:"url"`
	CreatedAt  string `json:"createdAt,omitempty"`
	UpdatedAt  string `json:"updatedAt,omitempty"`
}

type PullRequest struct {
	Repository string `json:"repo"`
	Number     int    `json:"number"`
	Title      string `json:"title"`
	URL        string `json:"url"`
	Base       string `json:"baseRefName,omitempty"`
	Head       string `json:"headRefName,omitempty"`
	HeadSHA    string `json:"headRefOid,omitempty"`
	Draft      bool   `json:"isDraft,omitempty"`
	UpdatedAt  string `json:"updatedAt,omitempty"`
}

type Classification struct {
	Repository        string   `json:"repo"`
	RunURL            string   `json:"run_url"`
	WorkflowRole      string   `json:"workflow_role"`
	RootCauseSummary  string   `json:"root_cause_summary"`
	Class             string   `json:"class"`
	Confidence        string   `json:"confidence"`
	RecommendedAction string   `json:"recommended_action"`
	SafeToAutomate    bool     `json:"safe_to_automate"`
	Evidence          []string `json:"evidence"`
	NeedsHuman        bool     `json:"needs_human"`
}

type Action struct {
	Repository   string `json:"repo"`
	Action       string `json:"action"`
	Status       string `json:"status"`
	WorkflowRole string `json:"workflow_role,omitempty"`
	RecordedAt   string `json:"recorded_at,omitempty"`
	RunURL       string `json:"run_url,omitempty"`
	Message      string `json:"message,omitempty"`
}

type ConfigError struct {
	Source  string `json:"source,omitempty"`
	Scope   string `json:"scope,omitempty"`
	Message string `json:"message"`
	URL     string `json:"url,omitempty"`
}

type Observation struct {
	SchemaVersion         int           `json:"schema_version"`
	CollectedAt           string        `json:"collected_at"`
	RepositorySource      string        `json:"repository_source"`
	Repositories          []string      `json:"repositories"`
	Workflows             []Workflow    `json:"workflows"`
	FailedRuns            []WorkflowRun `json:"failed_runs"`
	InProgressRuns        []WorkflowRun `json:"in_progress_runs"`
	WorkflowFilenameDrift []Workflow    `json:"workflow_filename_drift"`
	PullRequests          []PullRequest `json:"open_pull_requests"`
	TestingIssues         []Issue       `json:"testing_issues"`
	ConfigErrors          []ConfigError `json:"config_errors"`
}

type Snapshot struct {
	SchemaVersion         int              `json:"schema_version"`
	CollectedAt           string           `json:"collected_at"`
	RepositorySource      string           `json:"repository_source"`
	Repositories          []string         `json:"repositories"`
	FailedRuns            []WorkflowRun    `json:"failed_runs"`
	InProgressRuns        []WorkflowRun    `json:"in_progress_runs"`
	DisabledWorkflows     []Workflow       `json:"disabled_workflows"`
	WorkflowFilenameDrift []Workflow       `json:"workflow_filename_drift"`
	PullRequests          []PullRequest    `json:"pull_requests"`
	TestingIssues         []Issue          `json:"testing_issues"`
	ConfigErrors          []ConfigError    `json:"config_errors"`
	Classifications       []Classification `json:"classifications"`
	Actions               []Action         `json:"actions"`
}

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
		Classifications:       []Classification{},
		Actions:               []Action{},
	}
}

func (snapshot Snapshot) CollectedTime() (time.Time, error) {
	return time.Parse(time.RFC3339, snapshot.CollectedAt)
}
