// Package classifierstats defines immutable classifier observation contracts shared
// by maintenance, analytics queries and SQLite persistence. Decisions remain owned
// by triage; these records never authorize actions.
package classifierstats

import "encoding/json"

// Attempt identifies a GitHub job in an exact workflow attempt.
type Attempt struct {
	ID           string `json:"id"`
	Repository   string `json:"repository"`
	RunID        int64  `json:"run_id"`
	RunAttempt   int    `json:"run_attempt"`
	JobID        string `json:"job_id"`
	JobName      string `json:"job_name"`
	HeadSHA      string `json:"head_sha"`
	WorkflowPath string `json:"workflow_path"`
	JobURL       string `json:"job_url"`
	AttemptURL   string `json:"attempt_url"`
	FailedAt     string `json:"failed_at"`
	TimeSource   string `json:"time_source"`
}

// Match records one diagnosis, including its resolver-assigned explanatory role.
type Match struct {
	ID                     int64           `json:"id"`
	Classifier             string          `json:"classifier"`
	Family                 string          `json:"family"`
	Producer               string          `json:"producer"`
	Disposition            string          `json:"disposition"`
	Confidence             float64         `json:"confidence"`
	Role                   string          `json:"role"`
	Summary                string          `json:"summary"`
	Evidence               []string        `json:"evidence"`
	References             json.RawMessage `json:"references"`
	HumanReview            bool            `json:"human_review"`
	ConflictsWithAutomatic bool            `json:"conflicts_with_automatic"`
	Recovery               string          `json:"recovery"`
	Validation             []string        `json:"validation"`
}

// Evaluation is one immutable job assessment. Only successful canonical
// evaluations contribute to default counts. Failed evaluations keep no matches.
type Evaluation struct {
	ID                  string          `json:"id"`
	Attempt             Attempt         `json:"attempt"`
	PolicyRevision      string          `json:"policy_revision"`
	ApplicationRevision string          `json:"application_revision"`
	EvidenceVersion     int             `json:"evidence_version"`
	Digest              string          `json:"digest"`
	Origin              string          `json:"origin"`
	Profile             string          `json:"profile"`
	RecordedAt          string          `json:"recorded_at"`
	EvidenceRef         string          `json:"evidence_ref"`
	ExecutionID         string          `json:"execution_id"`
	Complete            bool            `json:"complete"`
	IncompleteReasons   []string        `json:"incomplete_reasons"`
	ExcludedReason      string          `json:"excluded_reason"`
	Status              string          `json:"status"`
	Error               string          `json:"error,omitempty"`
	JobDecision         json.RawMessage `json:"job_decision"`
	RunDecision         json.RawMessage `json:"run_decision"`
	Input               json.RawMessage `json:"input"`
	InputExpired        bool            `json:"input_expired"`
	Redacted            bool            `json:"redacted"`
	Matches             []Match         `json:"matches"`
}

// Coverage describes a durable ingestion checkpoint and any known gap.
type Coverage struct {
	Key        string `json:"key"`
	Repository string `json:"repository"`
	Status     string `json:"status"`
	Since      string `json:"since"`
	Through    string `json:"through"`
	UpdatedAt  string `json:"updated_at"`
	Error      string `json:"error,omitempty"`
	Cursor     int64  `json:"cursor"`
	Skipped    int64  `json:"skipped"`
}
