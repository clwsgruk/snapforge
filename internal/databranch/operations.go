package databranch

import (
	"errors"
	"fmt"
	"time"

	"github.com/clwsgruk/snapforge/internal/operation"
)

// Operation is the dashboard projection of one operation record. Its phases
// map one-to-one to GitHub Actions jobs and steps; repairs also list their
// candidate attempts.
type Operation struct {
	ID                   string                          `json:"id"`
	Kind                 operation.Kind                  `json:"kind"`
	Status               operation.Status                `json:"status"`
	Outcome              operation.Outcome               `json:"outcome,omitempty"`
	Reason               string                          `json:"reason,omitempty"`
	Subject              operation.Subject               `json:"subject,omitzero"`
	Lineage              operation.Lineage               `json:"lineage,omitzero"`
	RequestID            string                          `json:"request_id,omitempty"`
	Intent               *operation.Intent               `json:"intent,omitempty"`
	CreatedAt            time.Time                       `json:"created_at"`
	UpdatedAt            time.Time                       `json:"updated_at"`
	CompletedAt          time.Time                       `json:"completed_at,omitzero"`
	OperatorRetryAllowed bool                            `json:"operator_retry_allowed"`
	Budget               *RepairBudget                   `json:"budget,omitempty"`
	Phases               []Phase                         `json:"phases"`
	Attempts             []Attempt                       `json:"attempts,omitempty"`
	Receipts             []operation.EffectReceipt       `json:"receipts,omitempty"`
	PublicEvidence       []PublicEvidence                `json:"public_evidence,omitempty"`
	Evidence             []operation.EvidenceRef         `json:"evidence,omitempty"`
	RepairObservation    *RepairObservation              `json:"repair_observation,omitempty"`
	Owner                *operation.ClaimOwner           `json:"owner,omitempty"`
	ClassificationSource *operation.ClassificationSource `json:"classification_source,omitempty"`
	ClassificationResult *operation.ClassificationResult `json:"classification_result,omitempty"`
}

// RepairBudget is a repair's shared validation and revision iteration budget.
type RepairBudget struct {
	MaxIterations  int `json:"max_iterations"`
	UsedIterations int `json:"used_iterations"`
}

// Phase is one Actions job, or a step within it, that performed part of an operation.
type Phase struct {
	Name        string        `json:"name"`
	Job         string        `json:"job"`
	Step        string        `json:"step,omitempty"`
	Status      PhaseStatus   `json:"status"`
	Run         operation.Run `json:"run"`
	Iteration   int           `json:"iteration,omitempty"`
	StartedAt   time.Time     `json:"started_at,omitzero"`
	CompletedAt time.Time     `json:"completed_at,omitzero"`
}

// PhaseStatus follows the Actions job lifecycle and conclusion.
type PhaseStatus string

const (
	// PhaseQueued is waiting for a runner.
	PhaseQueued PhaseStatus = "queued"
	// PhaseInProgress is running.
	PhaseInProgress PhaseStatus = "in_progress"
	// PhaseSuccess concluded successfully.
	PhaseSuccess PhaseStatus = "success"
	// PhaseFailure concluded with a failure.
	PhaseFailure PhaseStatus = "failure"
	// PhaseCancelled was cancelled.
	PhaseCancelled PhaseStatus = "cancelled"
	// PhaseSkipped did not run.
	PhaseSkipped PhaseStatus = "skipped"
)

// Attempt is one repair candidate iteration: an agent edit followed by
// parity validation of the exact candidate.
type Attempt struct {
	Iteration int           `json:"iteration"`
	Status    AttemptStatus `json:"status"`
	// FailedValidator names the first validator that rejected the candidate.
	FailedValidator string       `json:"failed_validator,omitempty"`
	Diagnostic      string       `json:"diagnostic,omitempty"`
	PatchDigest     string       `json:"patch_digest,omitempty"`
	Validations     []Validation `json:"validations,omitempty"`
	Usage           Usage        `json:"usage"`
	StartedAt       time.Time    `json:"started_at"`
	CompletedAt     time.Time    `json:"completed_at,omitzero"`
	// Evidence holds redacted artifacts for this attempt, such as the
	// candidate patch and validator logs.
	Evidence []operation.EvidenceRef `json:"evidence,omitempty"`
}

// AttemptStatus is the result of one repair attempt.
type AttemptStatus string

const (
	// AttemptRunning has not finished validation.
	AttemptRunning AttemptStatus = "running"
	// AttemptValidated passed every validator.
	AttemptValidated AttemptStatus = "validated"
	// AttemptRejected failed a validator.
	AttemptRejected AttemptStatus = "rejected"
	// AttemptNoPatch produced no change.
	AttemptNoPatch AttemptStatus = "no-patch"
	// AttemptError stopped on an infrastructure, provider or time failure.
	AttemptError AttemptStatus = "error"
)

// Validation is one parity validator's result for an attempt.
type Validation struct {
	Name   string `json:"name"`
	Status string `json:"status"`
}

// Usage records model and runner consumption, without prices.
type Usage struct {
	Model         string `json:"model,omitempty"`
	InputTokens   int64  `json:"input_tokens"`
	OutputTokens  int64  `json:"output_tokens"`
	RunnerSeconds int64  `json:"runner_seconds"`
}

// Analytics summarizes classifier and model statistics recorded on the data branch.
type Analytics struct {
	Classifiers []AnalyticsGroup `json:"classifiers"`
	Days        []AnalyticsGroup `json:"days"`
	Models      []ModelUsage     `json:"models"`
}

// AnalyticsGroup counts classifier matches and failed jobs under one key.
type AnalyticsGroup struct {
	Key     string `json:"key"`
	Matches int    `json:"matches"`
	Jobs    int    `json:"jobs"`
}

// ModelUsage aggregates one pinned model's use for a purpose such as triage
// or repair. Cost is deliberately not recorded.
type ModelUsage struct {
	Model              string                    `json:"model"`
	Purpose            string                    `json:"purpose"`
	Operations         int                       `json:"operations"`
	Attempts           int                       `json:"attempts"`
	FirstPassValidated int                       `json:"first_pass_validated"`
	InputTokens        int64                     `json:"input_tokens"`
	OutputTokens       int64                     `json:"output_tokens"`
	RunnerSeconds      int64                     `json:"runner_seconds"`
	Outcomes           map[operation.Outcome]int `json:"outcomes"`
}

var outcomeLabels = map[operation.Outcome]string{
	operation.OutcomeValidated:                "Validated",
	operation.OutcomeRepairEvidenceWithheld:   "Repair evidence withheld",
	operation.OutcomeNoPatch:                  "No patch",
	operation.OutcomeValidationExhausted:      "Validation failed",
	operation.OutcomeTimeBudgetExhausted:      "Time budget exhausted",
	operation.OutcomeAgentImagePullFailed:     "Agent image pull failed",
	operation.OutcomeProviderKeyMissing:       "Provider key missing",
	operation.OutcomeProviderUnavailable:      "Provider unavailable",
	operation.OutcomeProviderRefusal:          "Provider refused",
	operation.OutcomeValidatorUnavailable:     "Validator unavailable",
	operation.OutcomeSkippedNoWriteCredential: "Skipped: no write credential",
	operation.OutcomeWorkerError:              "Worker error",
	operation.OutcomeTimedOut:                 "Timed out",
	operation.OutcomeInterrupted:              "Interrupted",
	operation.OutcomeCancelled:                "Cancelled",
	operation.OutcomeUnknown:                  "Outcome unknown",
	operation.OutcomeScanIncomplete:           "Scan incomplete",
	operation.OutcomeInventoryUnavailable:     "Inventory unavailable",
}

// Label returns the operator-facing status line, for example
// "Validation failed · 3 of 3 attempts" for an exhausted repair.
func (o Operation) Label() string {
	label, ok := outcomeLabels[o.Outcome]
	if !ok {
		label = string(o.Status)
		if o.Outcome != "" {
			label = string(o.Outcome)
		}
	}

	if o.Kind != operation.KindRepair || o.Budget == nil || !o.Status.Terminal() {
		return label
	}

	return fmt.Sprintf("%s · %d of %d attempts", label, len(o.Attempts), o.Budget.MaxIterations)
}

// ApplyNeedsReconciliation identifies an unresolved effect reservation or a
// sweep's provisional outcome. A follow-up can verify its remote result.
func (o Operation) ApplyNeedsReconciliation() bool {
	if o.Kind != operation.KindApply || o.Intent == nil {
		return false
	}

	switch o.Outcome {
	case "", operation.OutcomeUnknown, operation.OutcomeInterrupted, operation.OutcomeTimedOut, operation.OutcomeCancelled:
		return true
	default:
		return false
	}
}

// PublicEvidence associates a verified file with the immutable publishing event.
// Member is the relative name inside that event's evidence directory.
type PublicEvidence struct {
	EventID string                      `json:"event_id"`
	Member  string                      `json:"member"`
	Ref     operation.PublicEvidenceRef `json:"ref"`
}

// RepairObservation records the exact finding and classification used to admit a repair.
type RepairObservation struct {
	ObservationRef   string    `json:"observation_ref"`
	ObservedAt       time.Time `json:"observed_at"`
	ClassificationID string    `json:"classification_id"`
}

var errPublicEvidence = errors.New("invalid public evidence binding")

// Validate checks that member is a safe canonical path under the event's evidence directory.
func (e PublicEvidence) Validate() error {
	if e.Ref.Validate() != nil || !operation.ValidIdentifier(e.EventID) {
		return errPublicEvidence
	}

	switch e.Ref.Kind {
	case operation.PublicEvidencePatch:
		if e.Member == e.Ref.MemberPath() || (e.Member == operation.RepairCandidatePatchPath && e.Ref.Name == e.Member) {
			return nil
		}
	case operation.PublicEvidenceLog:
		if e.Member == e.Ref.MemberPath() || e.Member == "evidence/"+e.Ref.Name {
			return nil
		}
	}

	return errPublicEvidence
}

// MatchesEvent verifies the immutable binding between a projected operation and its transition.
func (op Operation) MatchesEvent(event operation.Envelope) bool {
	return op.ID == event.OperationID && op.Kind == event.Kind && op.Subject == event.Subject &&
		op.Lineage == event.Lineage && op.RequestID == event.RequestID &&
		(event.Intent == nil || op.Intent != nil && *op.Intent == *event.Intent)
}
