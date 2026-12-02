package operation

import (
	"bytes"
	"encoding/json"
	"errors"
	"fmt"
	"io"
	"regexp"
	"strconv"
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
	actorHandle  = regexp.MustCompile(`^[A-Za-z0-9](?:[A-Za-z0-9-]{0,38})(?:\[bot\])?$`)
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
	// RecoveryPhase identifies the claim phase observed by protected maintenance.
	RecoveryPhase string `json:"recovery_phase,omitempty"`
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
	// Actor is the server-verified GitHub handle associated with this event.
	// The publisher derives it from Actions metadata rather than worker logs.
	Actor string `json:"actor,omitempty"`
	// Intent is the API-bound operator decision or apply request.
	Intent *Intent `json:"intent,omitempty"`
	// Scan is reconcile's typed inventory and coverage result.
	Scan *Scan `json:"scan,omitempty"`
	// ScanBatch is one batch job's typed repository result.
	ScanBatch *ScanBatchResult `json:"scan_batch,omitempty"`
	// ScanResult binds coverage and repository files from one monitor job.
	ScanResult *ScanResult `json:"scan_result,omitempty"`
	// Classification reports the typed, exact-source result of agent triage.
	Classification *ClassificationResult `json:"classification,omitempty"`
	// Measure contains weekly branch measurements for a measure operation.
	Measure *Measure `json:"measure,omitempty"`
	// RepairAttempts contains this repair run's finished candidate iterations.
	RepairAttempts []RepairAttemptSummary `json:"repair_attempts,omitempty"`
	PublicEvidence []PublicEvidenceRef    `json:"public_evidence,omitempty"`
	// Receipt is the verified target effect of an apply operation.
	Receipt *EffectReceipt `json:"receipt,omitempty"`
	// Staging reports one separately executed repair staging transition.
	Staging *RepairStaging `json:"staging,omitempty"`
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
	p.check(e.Actor == "" || actorHandle.MatchString(e.Actor), "actor %q must be a GitHub-style handle", e.Actor)
	p.check(len(e.Evidence) <= MaxEvidence, "evidence exceeds %d references", MaxEvidence)

	e.validateRuns(&p)
	e.validateOutcome(&p)
	e.validateLinks(&p)
	e.validateSections(&p)
	e.validateRepairAttempts(&p)
	e.validatePublicEvidence(&p)

	if e.Intent != nil {
		p.check(e.Intent.Validate(e.Kind) == nil, "intent does not match the operation kind or action contract")
	}

	validateEffectReceipt(e, &p)
	validateRepairStaging(e, &p)
	validateClassification(e, &p)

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

func (e Envelope) validateSections(p *problems) {
	e.validateRecoveryPhase(p)

	if e.IsRecovered() {
		p.check(recoveredOutcome(e.Outcome), "sweep recorded_by requires a recovery outcome")
		p.check(e.Scan == nil && e.ScanBatch == nil && e.ScanResult == nil && e.Measure == nil && e.Intent == nil && e.Receipt == nil && e.RepairAttempts == nil && e.Staging == nil && len(e.Evidence) == 0,
			"a sweep-recorded recovery cannot include result sections or evidence")
	}

	if e.Kind == KindScan {
		p.check(e.RecordedBy == nil || e.IsRecovered(), "scan recorded_by is allowed only for a sweep's section-free recovered outcome")
		p.check(e.Run != nil && (e.Run.Workflow == "monitor.yml" || e.Run.Workflow == MonitorWorkflow), "scan envelopes must run in a monitor workflow")
		p.check(e.Run == nil || e.Run.Workflow != MonitorWorkflow || (e.Scan == nil && e.ScanBatch == nil),
			"monitor.yaml cannot report legacy scan sections")
	}

	p.check(e.Scan == nil || e.Kind == KindScan, "scan section applies only to scan operations")
	p.check(e.ScanBatch == nil || e.Kind == KindScan, "scan_batch section applies only to scan operations")
	p.check(e.Scan == nil || e.ScanBatch == nil, "scan and scan_batch sections are mutually exclusive")
	p.check(e.Measure == nil || e.Kind == KindMeasure, "measure section applies only to measure operations")

	if e.Scan != nil {
		e.Scan.validate(p)
		p.check(e.Run != nil && e.Scan.ID == ScanIDForRun(e.Run.ID), "scan.id must be scan-<run_id> for the reconcile run")

		if e.Run != nil {
			for _, batch := range e.Scan.Batches {
				p.check(batch.RunAttempt <= e.Run.Attempt, "scan batch %s run_attempt is after reconcile", batch.ID)
			}
		}
	}

	if e.ScanBatch != nil {
		e.ScanBatch.validate(p)
		p.check(e.Status == StatusRunning && e.Outcome == "", "scan_batch must be a running, non-terminal scan event")
		p.check(e.Run != nil && e.Run.Attempt == e.ScanBatch.RunAttempt, "scan_batch.run_attempt must match the executing run")
		p.check(e.Run != nil && e.ScanBatch.ScanID == ScanIDForRun(e.Run.ID), "scan_batch.scan_id must be scan-<run_id> for its run")
	}

	if e.Measure != nil {
		if err := e.Measure.Validate(); err != nil {
			p.check(false, "%v", err)
		}
	}

	if e.ScanResult != nil {
		e.ScanResult.validate(e, p)
	}

	scanResult := e.Outcome == OutcomeCompleted || e.Outcome == OutcomeScanIncomplete || e.Outcome == OutcomeInventoryUnavailable
	p.check(e.Kind != KindScan || !scanResult || e.Scan != nil || e.ScanBatch != nil || e.ScanResult != nil, "scan outcome %q requires a scan result section", e.Outcome)
	p.check(e.Kind != KindScan || e.Outcome != OutcomeInventoryUnavailable || e.Scan != nil || e.ScanResult != nil, "inventory-unavailable requires a scan coverage section")

	if e.Kind == KindScan && e.Scan != nil && (e.Outcome == OutcomeCompleted || e.Outcome == OutcomeScanIncomplete) {
		p.check(e.Scan.Inventory.Digest != "" && !e.Scan.Inventory.FetchedAt.IsZero(),
			"scan outcome %q requires the fetched inventory digest and timestamp", e.Outcome)
		p.check(e.Outcome != OutcomeCompleted || e.Scan.CoverageComplete(), "outcome=completed requires full repository coverage")
		p.check(e.Outcome != OutcomeScanIncomplete || !e.Scan.CoverageComplete(), "incomplete coverage must use outcome=scan-incomplete")
	}

	p.check(e.Kind != KindMeasure || e.Outcome != OutcomeCompleted || e.Measure != nil, "completed measure operation requires a measure section")
}

// ScanIDForRun returns the stable scan identity shared by every batch and
// reconcile attempt of one monitor run.
func ScanIDForRun(runID int64) string {
	return "scan-" + strconv.FormatInt(runID, 10)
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
