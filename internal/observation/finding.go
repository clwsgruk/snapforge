package observation

import "time"

// FindingStatus is the lifecycle of an observed maintenance problem.
type FindingStatus string

const (
	// FindingOpen is currently present and actionable.
	FindingOpen FindingStatus = "open"
	// FindingResolved is no longer present in the latest repository scan.
	FindingResolved FindingStatus = "resolved"
	// FindingSuperseded was replaced by newer evidence or a different identity.
	FindingSuperseded FindingStatus = "superseded"
)

// Finding is one stable repository-scoped problem across repeated observations.
// A zero ResolvedAt means the finding has not been resolved.
type Finding struct {
	ID             string        `json:"id"`
	Repository     string        `json:"repository"`
	Kind           string        `json:"kind"`
	Fingerprint    string        `json:"fingerprint"`
	Status         FindingStatus `json:"status"`
	Summary        string        `json:"summary"`
	SourceURL      string        `json:"source_url,omitempty"`
	ObservationRef string        `json:"observation_ref"`
	FirstSeenAt    time.Time     `json:"first_seen_at"`
	LastSeenAt     time.Time     `json:"last_seen_at"`
	ResolvedAt     time.Time     `json:"resolved_at"`
}

// Disposition is the authoritative triage outcome for a finding revision.
type Disposition string

const (
	// Transient indicates a guarded rerun or delayed recovery is appropriate.
	Transient Disposition = "transient"
	// NonTransient indicates repository changes may be required.
	NonTransient Disposition = "non-transient"
	// Blocked indicates resolution depends on an external service or prerequisite rather than a repository change.
	Blocked Disposition = "blocked"
	// Unknown indicates human classification is required.
	Unknown Disposition = "unknown"
)

// Classification is one immutable revision in a finding's triage history.
// Triage requires finite confidence in [0, 1]; Authoritative identifies a resolved
// policy outcome, rather than candidate evidence.
type Classification struct {
	ID               string      `json:"id"`
	FindingID        string      `json:"finding_id"`
	Repository       string      `json:"repository"`
	Revision         int         `json:"revision"`
	ClassifierID     string      `json:"classifier_id"`
	SourceURL        string      `json:"source_url,omitempty"` // Failed workflow observed by this revision.
	Disposition      Disposition `json:"disposition"`
	Confidence       float64     `json:"confidence"`
	Summary          string      `json:"summary"`
	Evidence         []string    `json:"evidence"`
	GitHubJobTimeout bool        `json:"github_job_timeout,omitempty"` // The resolver selected GitHub execution-time recovery.
	Authoritative    bool        `json:"authoritative"`
	CreatedAt        time.Time   `json:"created_at"`
}
