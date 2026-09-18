// Package harness defines durable maintenance records shared across capabilities.
package harness

import (
	"encoding/json"
	"time"
)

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
// ID, Repository, Fingerprint and ObservationRef are required by state.Store.
// UpsertFinding supplies an open status and first/last observation times when unset.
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
// AddClassification supplies CreatedAt and allocates a revision when Revision <= 0.
// Triage requires finite confidence in [0, 1]; Authoritative identifies a resolved
// policy outcome, rather than candidate evidence.
type Classification struct {
	ID            string      `json:"id"`
	FindingID     string      `json:"finding_id"`
	Repository    string      `json:"repository"`
	Revision      int         `json:"revision"`
	ClassifierID  string      `json:"classifier_id"`
	Disposition   Disposition `json:"disposition"`
	Confidence    float64     `json:"confidence"`
	Summary       string      `json:"summary"`
	Evidence      []string    `json:"evidence"`
	Authoritative bool        `json:"authoritative"`
	CreatedAt     time.Time   `json:"created_at"`
}

// ActionState is the lifecycle of a dashboard decision item.
type ActionState string

const (
	// ActionPending awaits an operator decision.
	ActionPending ActionState = "pending"
	// ActionApproved was approved by the configured operator.
	ActionApproved ActionState = "approved"
	// ActionRejected was rejected by the configured operator.
	ActionRejected ActionState = "rejected"
	// ActionRevision requests another remediation attempt with guidance.
	ActionRevision ActionState = "revision-requested"
	// ActionAcknowledged records acknowledgement of informational work.
	ActionAcknowledged ActionState = "acknowledged"
	// ActionInvalidated can no longer be acted on because its bound inputs changed.
	ActionInvalidated ActionState = "invalidated"
)

// ActionItem is one durable dashboard notification or decision request.
// CreateActionItem requires ID, Repository, BindingHash and Nonce; it supplies
// a pending state and creation time when unset. A zero ExpiresAt means no expiry;
// a zero DecidedAt means no decision has been recorded. BindingHash is an opaque
// binding to kind-specific inputs, and Nonce identifies the decision challenge.
type ActionItem struct {
	ID          string      `json:"id"`
	Kind        string      `json:"kind"`
	Repository  string      `json:"repository"`
	FindingID   string      `json:"finding_id,omitempty"`
	ExecutionID string      `json:"execution_id,omitempty"`
	ProposalID  string      `json:"proposal_id,omitempty"`
	Title       string      `json:"title"`
	Summary     string      `json:"summary"`
	State       ActionState `json:"state"`
	BindingHash string      `json:"binding_hash"`
	Nonce       string      `json:"nonce"`
	CreatedAt   time.Time   `json:"created_at"`
	ExpiresAt   time.Time   `json:"expires_at"`
	DecidedAt   time.Time   `json:"decided_at"`
	DecidedBy   string      `json:"decided_by,omitempty"`
	Guidance    string      `json:"guidance,omitempty"`
}

// Decision is input authenticated by its consumer for resolving one action item.
// The decision boundary verifies Actor, Nonce and BindingHash against the action.
type Decision struct {
	ActionID    string      `json:"action_id"`
	Nonce       string      `json:"nonce"`
	BindingHash string      `json:"binding_hash"`
	State       ActionState `json:"state"`
	Actor       string      `json:"actor"`
	Guidance    string      `json:"guidance,omitempty"`
	Disposition Disposition `json:"disposition,omitempty"`
}

// PendingDecision is a transactional outbox record awaiting DBOS delivery.
type PendingDecision struct {
	ActionID    string          `json:"action_id"`
	ExecutionID string          `json:"execution_id"`
	Payload     json.RawMessage `json:"payload"`
}

// ProposalStatus is the lifecycle of an agent-produced repository change.
type ProposalStatus string

const (
	// ProposalPreparing means remediation or validation is in progress.
	ProposalPreparing ProposalStatus = "preparing"
	// ProposalAwaitingApproval has a validated staging commit and no PR.
	ProposalAwaitingApproval ProposalStatus = "awaiting-approval"
	// ProposalRejected records an operator rejection.
	ProposalRejected ProposalStatus = "rejected"
	// ProposalApproved permits PR creation for the exact bound commit.
	ProposalApproved ProposalStatus = "approved"
	// ProposalSubmitted has an associated pull request.
	ProposalSubmitted ProposalStatus = "submitted"
	// ProposalInvalidated no longer matches its patch, validation, or base.
	ProposalInvalidated ProposalStatus = "invalidated"
)

// Proposal records an immutable patch and its staging/submission state.
// SaveProposal requires identity, finding, execution, repository and an explicit
// status. It supplies CreatedAt and defaults UpdatedAt to CreatedAt when unset.
// Patch and validation bindings stay fixed as publication status changes.
type Proposal struct {
	ID                string         `json:"id"`
	FindingID         string         `json:"finding_id"`
	ExecutionID       string         `json:"execution_id"`
	Repository        string         `json:"repository"`
	BaseSHA           string         `json:"base_sha"`
	PatchRef          string         `json:"patch_ref"`
	PatchHash         string         `json:"patch_hash"`
	ValidationRef     string         `json:"validation_ref"`
	ValidationHash    string         `json:"validation_hash"`
	StagingRepository string         `json:"staging_repository,omitempty"`
	StagingBranch     string         `json:"staging_branch,omitempty"`
	StagingCommitSHA  string         `json:"staging_commit_sha,omitempty"`
	PullRequestURL    string         `json:"pull_request_url,omitempty"`
	Status            ProposalStatus `json:"status"`
	CreatedAt         time.Time      `json:"created_at"`
	UpdatedAt         time.Time      `json:"updated_at"`
}
