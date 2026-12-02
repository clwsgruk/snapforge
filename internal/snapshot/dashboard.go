package snapshot

import (
	"bytes"
	"encoding/json"
	"errors"
	"fmt"
	"io"
	"time"

	"github.com/clwsgruk/snapforge/internal/observation"
	"github.com/clwsgruk/snapforge/internal/operation"
)

// DashboardSchemaVersion identifies the dashboard.json contract on the data branch.
const DashboardSchemaVersion = "snapforge-dashboard-v1"

// MaxDashboardBytes bounds a decoded dashboard.json. It matches the largest
// file the GitHub Contents API serves with the raw media type.
const MaxDashboardBytes = 100 << 20

var (
	// ErrInvalidDashboard reports a dashboard.json that violates the contract.
	ErrInvalidDashboard = errors.New("invalid dashboard snapshot")

	errDashboardEmpty    = errors.New("dashboard snapshot is empty")
	errDashboardTooLarge = errors.New("dashboard snapshot exceeds the size limit")
	errDashboardTrailing = errors.New("dashboard snapshot must contain one JSON value")
)

// Dashboard is the versioned dashboard.json projection that the publisher
// regenerates in every data-branch commit. It can be rebuilt from the records
// committed alongside it, and a reader that pins one commit sees one coherent
// view. The repository is public: every field is world-readable, so the
// projection carries only redacted text, no credentials, no cost data and no
// host-local dashboard configuration.
//
// GeneratedAt is when the publisher built the projection. Observation times
// stay per repository in Coverage and Observations.CollectedAt; neither is
// the browser's poll time.
type Dashboard struct {
	SchemaVersion string    `json:"schema_version"`
	GeneratedAt   time.Time `json:"generated_at"`
	// ApplicationVersion is the revision of the publisher that generated the projection.
	ApplicationVersion string   `json:"application_version"`
	Schedule           Schedule `json:"schedule"`
	// WritesEnabled reports whether the target-write credential (the clwsgruk
	// PAT secret) was present for the latest effect job. While it is false,
	// every target effect records skipped-no-write-credential. It replaces
	// the legacy write-actions setting.
	WritesEnabled bool `json:"writes_enabled"`
	// LastScan is the most recent scan operation, whatever its status.
	LastScan *Scan `json:"last_scan,omitempty"`
	// PublicationBacklog reports unprocessed or expired evidence rather than
	// presenting a long publication gap as a healthy, current feed.
	PublicationBacklog *PublicationBacklog `json:"publication_backlog,omitempty"`
	// LatestMeasurement is the newest weekly stats record projected for operators.
	LatestMeasurement *Measurement `json:"latest_measurement,omitempty"`
	// LastCompletedScanAt is when a scan last finished reconcile with a
	// complete or incomplete result; see ScanOverdue.
	LastCompletedScanAt time.Time `json:"last_completed_scan_at,omitzero"`
	InventoryDigest     string    `json:"inventory_digest,omitempty"`
	// Observations is the merged latest observation of every repository,
	// in the existing dashboard API shape.
	Observations    Snapshot                     `json:"observations"`
	Coverage        []RepositoryCoverage         `json:"coverage"`
	Findings        []observation.Finding        `json:"findings"`
	Classifications []observation.Classification `json:"classification_history"`
	Operations      []Operation                  `json:"operations"`
	PendingActions  []PendingAction              `json:"pending_actions"`
	AllowedControls []Control                    `json:"allowed_controls"`
	Analytics       Analytics                    `json:"analytics"`
	// Settings are the effective non-secret settings the workers ran with.
	Settings    map[string]json.RawMessage `json:"settings"`
	Quarantined []QuarantineEntry          `json:"quarantined"`
	Audit       []AuditEntry               `json:"audit"`
}

// Scan summarizes one monitor scan.
type Scan struct {
	ID          string            `json:"id"`
	OperationID string            `json:"operation_id"`
	Status      ScanStatus        `json:"status"`
	Outcome     operation.Outcome `json:"outcome,omitempty"`
	Reason      string            `json:"reason,omitempty"`
	Trigger     string            `json:"trigger"`
	Run         operation.Run     `json:"run"`
	StartedAt   time.Time         `json:"started_at"`
	CompletedAt time.Time         `json:"completed_at,omitzero"`
	Inventory   Inventory         `json:"inventory"`
	// ExpectedBatches and ReturnedBatches compare the manifest with the
	// batch results that reached reconcile.
	ExpectedBatches      int      `json:"expected_batches"`
	ReturnedBatches      int      `json:"returned_batches"`
	MissingRepositories  []string `json:"missing_repositories,omitempty"`
	ReturnedRepositories int      `json:"returned_repositories,omitempty"`
	CompleteRepositories int      `json:"complete_repositories,omitempty"`
}

// ScanStatus is the coverage result of a scan.
type ScanStatus string

const (
	// ScanRunning has not reached reconcile.
	ScanRunning ScanStatus = "running"
	// ScanComplete returned every expected batch.
	ScanComplete ScanStatus = "complete"
	// ScanIncomplete missed at least one batch; missing repositories keep
	// their previous observations and timestamps.
	ScanIncomplete ScanStatus = "incomplete"
	// ScanFailed produced no observations, for example when the inventory fetch failed.
	ScanFailed ScanStatus = "failed"
)

// Inventory records the Tokenator manifest a scan used.
type Inventory struct {
	Source       string    `json:"source"`
	URL          string    `json:"url,omitempty"`
	FetchedAt    time.Time `json:"fetched_at,omitzero"`
	Digest       string    `json:"digest,omitempty"`
	Repositories int       `json:"repositories"`
}

// RepositoryCoverage records when each monitored repository was last observed.
type RepositoryCoverage struct {
	Repository  string    `json:"repository"`
	CollectedAt time.Time `json:"collected_at,omitzero"`
	ScanID      string    `json:"scan_id,omitempty"`
	// Stale is true when the latest scan did not return this repository.
	Stale bool `json:"stale"`
}

// ActionState is the lifecycle of a dashboard pending action.
type ActionState string

const (
	// ActionPending awaits an operator decision.
	ActionPending ActionState = "pending"
	// ActionSubmitted has a dispatched decision request whose outcome is not yet recorded.
	ActionSubmitted ActionState = "submitted"
	// ActionApproved was approved by the operator.
	ActionApproved ActionState = "approved"
	// ActionRejected was rejected by the operator.
	ActionRejected ActionState = "rejected"
	// ActionRevisionRequested asked for another repair iteration.
	ActionRevisionRequested ActionState = "revision-requested"
	// ActionAcknowledged acknowledged informational work.
	ActionAcknowledged ActionState = "acknowledged"
	// ActionInvalidated can no longer be acted on because its bound inputs changed.
	ActionInvalidated ActionState = "invalidated"
)

// PendingAction is one dashboard decision or notification awaiting an operator.
// RequestID and SubmittedAt identify the latest dispatched decision request;
// its authoritative outcome arrives with the operation that serves it.
type PendingAction struct {
	ID          string      `json:"id"`
	Kind        string      `json:"kind"`
	Repository  string      `json:"repository"`
	FindingID   string      `json:"finding_id,omitempty"`
	OperationID string      `json:"operation_id,omitempty"`
	ProposalID  string      `json:"proposal_id,omitempty"`
	Title       string      `json:"title"`
	Summary     string      `json:"summary"`
	State       ActionState `json:"state"`
	RequestID   string      `json:"request_id,omitempty"`
	SubmittedAt time.Time   `json:"submitted_at,omitzero"`
	BindingHash string      `json:"binding_hash"`
	CreatedAt   time.Time   `json:"created_at"`
	ExpiresAt   time.Time   `json:"expires_at,omitzero"`
	// EvidenceStale marks a proposal whose evidence nears expiry; it needs
	// revalidation before approval.
	EvidenceStale bool            `json:"evidence_stale"`
	Review        *ProposalReview `json:"review,omitempty"`
	Effect        *EffectBinding  `json:"effect,omitempty"`
}

// ProposalReview exposes the exact staged change behind a pending approval.
type ProposalReview struct {
	BaseSHA           string `json:"base_sha"`
	StagingRepository string `json:"staging_repository"`
	StagingBranch     string `json:"staging_branch"`
	StagingCommitSHA  string `json:"staging_commit_sha"`
	PatchDigest       string `json:"patch_digest"`
	ValidationDigest  string `json:"validation_digest,omitempty"`
	FailureURL        string `json:"failure_url,omitempty"`
}

// Control is an allowlisted operator action and whether it is offered now.
// The dashboard maps Action to a fixed workflow; SubjectID and BindingHash
// are carried in the dispatch and rechecked by the decision job.
type Control struct {
	Action      string `json:"action"`
	SubjectID   string `json:"subject_id,omitempty"`
	BindingHash string `json:"binding_hash,omitempty"`
	Enabled     bool   `json:"enabled"`
	Reason      string `json:"reason,omitempty"`
}

// PublicationBacklog marks evidence that could not be processed before its
// retention window or before the collector's page limit.
type PublicationBacklog struct {
	OldestUnprocessedAt time.Time `json:"oldest_unprocessed_at"`
	LagSeconds          int64     `json:"lag_seconds"`
	PageLimitReached    bool      `json:"page_limit_reached"`
	RetentionGap        bool      `json:"retention_gap"`
}

// QuarantineEntry describes an artifact or event that was acknowledged without
// being applied. Operators can repair or discard the source artifact and retry
// under a new event ID; the original reason remains visible at this head.
type QuarantineEntry struct {
	ArtifactID int64  `json:"artifact_id,omitempty"`
	EventID    string `json:"event_id"`
	// ClaimedEventID is unverified text from an artifact name, retained only to
	// help an operator investigate. It is never used as the audit identity.
	ClaimedEventID string         `json:"claimed_event_id,omitempty"`
	OperationID    string         `json:"operation_id,omitempty"`
	Run            *operation.Run `json:"run,omitempty"`
	Reason         string         `json:"reason"`
	RecordedAt     time.Time      `json:"recorded_at"`
}

// AuditEntry summarizes one immutable audit record on the data branch.
// Actor is a GitHub-style handle: the configured operator handle for human
// decisions, or the GitHub actor such as github-actions[bot]. It is never an
// email address.
type AuditEntry struct {
	EventID     string            `json:"event_id"`
	RecordedAt  time.Time         `json:"recorded_at"`
	OperationID string            `json:"operation_id"`
	Kind        operation.Kind    `json:"kind"`
	Action      string            `json:"action"`
	Repository  string            `json:"repository,omitempty"`
	Actor       string            `json:"actor"`
	Status      operation.Status  `json:"status"`
	Outcome     operation.Outcome `json:"outcome,omitempty"`
	RequestID   string            `json:"request_id,omitempty"`
	Run         *operation.Run    `json:"run,omitempty"`
	URL         string            `json:"url,omitempty"`
	Reason      string            `json:"reason,omitempty"`
}

// DecodeDashboard strictly decodes and validates one dashboard.json.
func DecodeDashboard(data []byte) (Dashboard, error) {
	if len(bytes.TrimSpace(data)) == 0 {
		return Dashboard{}, errDashboardEmpty
	}

	if len(data) > MaxDashboardBytes {
		return Dashboard{}, errDashboardTooLarge
	}

	decoder := json.NewDecoder(bytes.NewReader(data))
	decoder.DisallowUnknownFields()

	var dashboard Dashboard

	err := decoder.Decode(&dashboard)
	if err != nil {
		return Dashboard{}, fmt.Errorf("decode dashboard snapshot: %w", err)
	}

	_, err = decoder.Token()
	if !errors.Is(err, io.EOF) {
		return Dashboard{}, errDashboardTrailing
	}

	err = dashboard.Validate()
	if err != nil {
		return Dashboard{}, err
	}

	return dashboard, nil
}

// Encode validates d and returns its canonical encoding: two-space indented
// JSON in struct field order, with sorted map keys and a trailing newline,
// so successive data-branch commits produce small diffs.
func (d Dashboard) Encode() ([]byte, error) {
	err := d.Validate()
	if err != nil {
		return nil, err
	}

	data, err := json.MarshalIndent(d, "", "  ")
	if err != nil {
		return nil, fmt.Errorf("encode dashboard snapshot: %w", err)
	}

	return append(data, '\n'), nil
}

// EvidenceRefs returns every evidence reference held by operations and their
// attempts, in snapshot order.
func (d Dashboard) EvidenceRefs() []operation.EvidenceRef {
	var refs []operation.EvidenceRef

	for _, op := range d.Operations {
		refs = append(refs, op.Evidence...)
		for _, attempt := range op.Attempts {
			refs = append(refs, attempt.Evidence...)
		}
	}

	return refs
}
