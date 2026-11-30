package operation

import (
	"bytes"
	"encoding/json"
	"errors"
	"fmt"
	"io"
	"regexp"
	"strings"
	"time"
)

// SchemaVersion identifies the envelope JSON contract.
const SchemaVersion = "snapforge-operation-envelope-v1"

const (
	// MaxRepairIterations is the number of candidate iterations one repair may
	// spend, shared by validation failures and operator revisions.
	MaxRepairIterations = 3
	// MaxEnvelopeBytes bounds an encoded envelope.
	MaxEnvelopeBytes = 1 << 20
	// MaxEvidence bounds the number of evidence references in one envelope.
	MaxEvidence = 256
)

var (
	// ErrInvalid reports an envelope that violates the contract.
	ErrInvalid = errors.New("invalid operation envelope")

	errEmpty    = errors.New("operation envelope is empty")
	errTooLarge = errors.New("operation envelope exceeds the size limit")
	errTrailing = errors.New("operation envelope must contain one JSON value")

	identifier   = regexp.MustCompile(`^[A-Za-z0-9][A-Za-z0-9._:-]{0,127}$`)
	artifactName = regexp.MustCompile(`^[A-Za-z0-9][A-Za-z0-9._-]{0,255}$`)
	evidenceKind = regexp.MustCompile(`^[a-z][a-z0-9-]{0,63}$`)
	digest       = regexp.MustCompile(`^sha256:[0-9a-f]{64}$`)
	repository   = regexp.MustCompile(`^[A-Za-z0-9_.-]+/[A-Za-z0-9_.-]+$`)
	workflow     = regexp.MustCompile(`^[A-Za-z0-9_.-]+\.ya?ml$`)
)

// Envelope is one immutable operation transition reported by a workflow job.
// EventID identifies the transition for deduplication; replaying an envelope
// with the same EventID and digest has no further effect.
type Envelope struct {
	SchemaVersion string `json:"schema_version"`
	EventID       string `json:"event_id"`
	OperationID   string `json:"operation_id"`
	Kind          Kind   `json:"kind"`
	// Run is the workflow run attempt executing the operation. It is absent
	// only for a pending operation recorded before dispatch.
	Run *Run `json:"run,omitempty"`
	// RecordedBy is the run that produced this envelope when it differs from
	// Run, such as a reconcile recording pending work or a sweep recording a
	// lost run's outcome.
	RecordedBy *Run `json:"recorded_by,omitempty"`
	// RepairIteration is the 1-based candidate iteration for repairs and zero
	// for other kinds or before the first repair attempt.
	RepairIteration int     `json:"repair_iteration,omitempty"`
	Status          Status  `json:"status"`
	Outcome         Outcome `json:"outcome,omitempty"`
	// Reason is redacted, bounded diagnostic text. Envelopes are published to
	// a world-readable branch, so producers pass reasons through Diagnostic
	// and Validate rejects any reason that Diagnostic would change.
	Reason               string        `json:"reason,omitempty"`
	OccurredAt           time.Time     `json:"occurred_at"`
	Subject              Subject       `json:"subject,omitzero"`
	Evidence             []EvidenceRef `json:"evidence,omitempty"`
	OperatorRetryAllowed bool          `json:"operator_retry_allowed"`
	Lineage              Lineage       `json:"lineage,omitzero"`
	// RequestID is the operator dispatch request this operation serves.
	RequestID string `json:"request_id,omitempty"`
}

// Run identifies one attempt of a GitHub Actions workflow run in the
// controller repository.
type Run struct {
	Repository string `json:"repository"`
	Workflow   string `json:"workflow"`
	ID         int64  `json:"run_id"`
	Attempt    int    `json:"run_attempt"`
	JobID      int64  `json:"job_id,omitempty"`
}

// Subject identifies the target of an operation. ActionID names the
// dashboard pending action a decision or apply operation acts on.
type Subject struct {
	Repository string `json:"repository,omitempty"`
	FindingID  string `json:"finding_id,omitempty"`
	ProposalID string `json:"proposal_id,omitempty"`
	ActionID   string `json:"action_id,omitempty"`
}

// Lineage links an operation to the operation that started it and, for an
// operator retry, to the operation it retries with a fresh budget.
type Lineage struct {
	ParentOperationID string `json:"parent_operation_id,omitempty"`
	RetryOf           string `json:"retry_of,omitempty"`
}

// EvidenceRef points to an Actions artifact. The controller repository is
// public, so artifacts, logs and the data branch are world-readable: evidence
// must contain only material already passed through Diagnostic or an
// equivalent redaction, never credentials or provider sessions. Redacted is
// the producer's attestation of that and Validate requires it. Name and Kind
// are restricted to identifier characters. Artifacts expire and cannot be
// extended, so ExpiresAt is always recorded.
type EvidenceRef struct {
	Name       string    `json:"name"`
	Kind       string    `json:"kind,omitempty"`
	Digest     string    `json:"digest"`
	RunID      int64     `json:"run_id"`
	RunAttempt int       `json:"run_attempt"`
	ArtifactID int64     `json:"artifact_id,omitempty"`
	ExpiresAt  time.Time `json:"expires_at"`
	Redacted   bool      `json:"redacted"`
}

// EligibleForStaging reports whether e is an explicitly validated repair
// candidate from at least one iteration, with evidence produced by the same
// run attempt. Callers still verify the evidence digests and bindings.
func (e Envelope) EligibleForStaging() bool {
	if e.Kind != KindRepair || e.Status != StatusSucceeded || e.Outcome != OutcomeValidated ||
		e.RepairIteration < 1 || e.Run == nil || len(e.Evidence) == 0 || e.Validate() != nil {
		return false
	}

	for _, evidence := range e.Evidence {
		if evidence.RunID != e.Run.ID || evidence.RunAttempt != e.Run.Attempt {
			return false
		}
	}

	return true
}

// Decode strictly decodes and validates one envelope. Callers that must
// account for a worker regardless of its output use Normalize instead.
func Decode(data []byte) (Envelope, error) {
	if len(bytes.TrimSpace(data)) == 0 {
		return Envelope{}, errEmpty
	}

	if len(data) > MaxEnvelopeBytes {
		return Envelope{}, errTooLarge
	}

	decoder := json.NewDecoder(bytes.NewReader(data))
	decoder.DisallowUnknownFields()

	var envelope Envelope

	err := decoder.Decode(&envelope)
	if err != nil {
		return Envelope{}, fmt.Errorf("decode operation envelope: %w", err)
	}

	_, err = decoder.Token()
	if !errors.Is(err, io.EOF) {
		return Envelope{}, errTrailing
	}

	err = envelope.Validate()
	if err != nil {
		return Envelope{}, err
	}

	return envelope, nil
}

// Validate checks e against the envelope contract. All violations are
// reported together, wrapped in ErrInvalid.
func (e Envelope) Validate() error {
	var p problems

	p.check(e.SchemaVersion == SchemaVersion, "schema_version %q is not %q", e.SchemaVersion, SchemaVersion)
	p.check(identifier.MatchString(e.EventID), "event_id %q is not a valid identifier", e.EventID)
	p.check(identifier.MatchString(e.OperationID), "operation_id %q is not a valid identifier", e.OperationID)
	p.check(e.Kind.valid(), "kind %q is not recognised", e.Kind)
	p.check(e.Status.valid(), "status %q is not recognised", e.Status)
	p.check(!e.OccurredAt.IsZero(), "occurred_at is required")
	p.check(IsDiagnostic(e.Reason), "reason must be redacted, bounded text; pass it through Diagnostic")
	p.check(len(e.Evidence) <= MaxEvidence, "evidence exceeds %d references", MaxEvidence)

	e.validateRuns(&p)
	e.validateOutcome(&p)
	e.validateLinks(&p)

	for index, evidence := range e.Evidence {
		evidence.validate(&p, fmt.Sprintf("evidence[%d]", index))
	}

	return p.err()
}

type problems []string

func (p *problems) check(ok bool, format string, args ...any) {
	if !ok {
		*p = append(*p, fmt.Sprintf(format, args...))
	}
}

func (p problems) err() error {
	if len(p) == 0 {
		return nil
	}

	return fmt.Errorf("%w: %s", ErrInvalid, strings.Join(p, "; "))
}

func (e Envelope) validateRuns(p *problems) {
	switch {
	case e.Run != nil:
		e.Run.validate(p, "run")
	case e.Status != StatusPending:
		p.check(false, "run is required unless the operation is pending")
	case e.RecordedBy == nil:
		p.check(false, "a pending operation requires recorded_by")
	}

	if e.RecordedBy != nil {
		e.RecordedBy.validate(p, "recorded_by")
	}
}

func (e Envelope) validateOutcome(p *problems) {
	if !e.Status.Terminal() {
		p.check(e.Outcome == "", "status %q must not carry an outcome", e.Status)
		p.check(!e.OperatorRetryAllowed, "status %q cannot be retried", e.Status)

		return
	}

	rule, known := outcomeRules[e.Outcome]

	switch {
	case !known:
		p.check(false, "outcome %q is not recognised", e.Outcome)
	case rule.status != e.Status:
		p.check(false, "outcome %q requires status %q, not %q", e.Outcome, rule.status, e.Status)
	case !e.Outcome.permits(e.Kind):
		p.check(false, "outcome %q does not apply to %s operations", e.Outcome, e.Kind)
	case e.OperatorRetryAllowed && !rule.retryable:
		p.check(false, "outcome %q cannot be retried", e.Outcome)
	}

	p.check(e.Outcome != OutcomeValidationExhausted || e.RepairIteration == MaxRepairIterations,
		"validation-exhausted requires repair_iteration %d", MaxRepairIterations)
	p.check(!rule.attempted || e.RepairIteration >= 1, "outcome %q requires repair_iteration of at least 1", e.Outcome)
}

func (e Envelope) validateLinks(p *problems) {
	if e.Kind == KindRepair {
		p.check(e.RepairIteration >= 0 && e.RepairIteration <= MaxRepairIterations, "repair_iteration must be between 0 and %d", MaxRepairIterations)
	} else {
		p.check(e.RepairIteration == 0, "repair_iteration applies only to repair operations")
	}

	p.check(e.Kind != KindDecision || e.RequestID != "", "decision operations require request_id")

	for _, field := range []struct{ name, value string }{
		{name: "request_id", value: e.RequestID},
		{name: "lineage.parent_operation_id", value: e.Lineage.ParentOperationID},
		{name: "lineage.retry_of", value: e.Lineage.RetryOf},
		{name: "subject.finding_id", value: e.Subject.FindingID},
		{name: "subject.proposal_id", value: e.Subject.ProposalID},
		{name: "subject.action_id", value: e.Subject.ActionID},
	} {
		p.check(field.value == "" || identifier.MatchString(field.value), "%s %q is not a valid identifier", field.name, field.value)
	}

	p.check(e.Subject.Repository == "" || repository.MatchString(e.Subject.Repository), "subject.repository %q must be owner/name", e.Subject.Repository)
	p.check(e.Lineage.RetryOf == "" || e.Lineage.RetryOf != e.OperationID, "an operation cannot retry itself")
	p.check(e.Lineage.ParentOperationID == "" || e.Lineage.ParentOperationID != e.OperationID, "an operation cannot be its own parent")
}

func (r Run) validate(p *problems, field string) {
	p.check(repository.MatchString(r.Repository), "%s.repository %q must be owner/name", field, r.Repository)
	p.check(workflow.MatchString(r.Workflow), "%s.workflow %q must be a workflow file name", field, r.Workflow)
	p.check(r.ID > 0 && r.Attempt > 0 && r.JobID >= 0, "%s run_id and run_attempt must be positive", field)
}

// Validate checks one evidence reference against the envelope contract,
// wrapping violations in ErrInvalid. Snapshot validation applies the same
// rules to the evidence it publishes.
func (r EvidenceRef) Validate() error {
	var p problems

	r.validate(&p, "evidence")

	return p.err()
}

func (r EvidenceRef) validate(p *problems, field string) {
	p.check(artifactName.MatchString(r.Name) && IsDiagnostic(r.Name), "%s.name must be a redacted artifact name of identifier characters", field)
	p.check(r.Kind == "" || (evidenceKind.MatchString(r.Kind) && IsDiagnostic(r.Kind)), "%s.kind must be redacted lowercase identifier characters", field)
	p.check(digest.MatchString(r.Digest), "%s.digest %q must be sha256:<64 lowercase hex>", field, r.Digest)
	p.check(r.RunID > 0 && r.RunAttempt > 0 && r.ArtifactID >= 0, "%s run_id and run_attempt must be positive", field)
	p.check(!r.ExpiresAt.IsZero(), "%s.expires_at is required", field)
	p.check(r.Redacted, "%s must reference redacted material", field)
}
