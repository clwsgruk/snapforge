package operation

import (
	"crypto/sha256"
	"encoding/hex"
	"errors"
	"strconv"
	"strings"
	"time"
)

// StepOutcome is a GitHub Actions steps.<id>.outcome value, observed before
// continue-on-error is applied.
type StepOutcome string

const (
	// StepSuccess reports that the worker step exited zero.
	StepSuccess StepOutcome = "success"
	// StepFailure reports that the worker step exited non-zero.
	StepFailure StepOutcome = "failure"
	// StepCancelled reports that the worker step was cancelled.
	StepCancelled StepOutcome = "cancelled"
	// StepSkipped reports that the worker step did not run.
	StepSkipped StepOutcome = "skipped"
)

var (
	errBindingMismatch   = errors.New("operation envelope does not match the expected operation and run")
	errSubjectMismatch   = errors.New("operation envelope subject, lineage or request does not match the dispatch")
	errIterationMismatch = errors.New("operation envelope repair_iteration is outside the dispatched budget")
	errRecordedBy        = errors.New("operation envelope recorded_by was not set by the reporter")
	errNotTerminal       = errors.New("operation envelope does not report a terminal outcome")
)

// Expected is the operation binding a reporter knows independently of the
// worker's output: the dispatched operation, subject, lineage and request,
// the run executing it and the observed worker step outcome.
type Expected struct {
	OperationID string
	Kind        Kind
	Run         Run
	// RecordedBy is the reporting run when it differs from Run, such as a
	// sweep; workers cannot nominate one themselves.
	RecordedBy *Run
	// RepairIteration is the number of iterations the repair had used when
	// this run was dispatched: zero for a new repair or retry, more for a
	// revision. The run may only advance it, up to MaxRepairIterations. An
	// outcome that implies a candidate attempt (validated, no-patch,
	// validation-exhausted) must report a new iteration, above the dispatched
	// count; other outcomes, such as worker-error or time-budget-exhausted
	// before any attempt, may report the dispatched count unchanged.
	RepairIteration int
	Subject         Subject
	Lineage         Lineage
	RequestID       string
	IntentDigest    string
	Intent          *Intent
	StepOutcome     StepOutcome
	// OccurredAt is the reporter's observation time, used for synthesized records.
	OccurredAt time.Time
}

// Normalize returns the envelope a reporter submits for one worker result.
// A valid terminal envelope bound to the expected operation, run, subject,
// lineage, request and repair budget is returned unchanged, whatever the step
// outcome. Anything else, including empty, malformed, oversized, unredacted
// or mismatched output, produces only a FailureRecord; the returned error
// explains why the output was rejected. Normalize never redacts or rewrites
// worker output: a reason that Diagnostic would change is rejected.
func Normalize(data []byte, expected Expected) (Envelope, error) {
	envelope, err := Decode(data)
	if err == nil {
		err = expected.check(envelope)
	}

	if err != nil {
		return FailureRecord(expected, err), err
	}

	return envelope, nil
}

func (x Expected) check(envelope Envelope) error {
	if envelope.OperationID != x.OperationID || envelope.Kind != x.Kind || envelope.Run == nil ||
		envelope.Run.Repository != x.Run.Repository || envelope.Run.Workflow != x.Run.Workflow ||
		envelope.Run.ID != x.Run.ID || envelope.Run.Attempt != x.Run.Attempt {
		return errBindingMismatch
	}

	if envelope.Subject != x.Subject || envelope.Lineage != x.Lineage || envelope.RequestID != x.RequestID {
		return errSubjectMismatch
	}

	if x.IntentDigest != "" && (envelope.Intent == nil || x.IntentDigest != envelope.Intent.Digest()) {
		return errSubjectMismatch
	}

	if x.Kind == KindRepair {
		used := envelope.RepairIteration
		if used < x.RepairIteration || used > MaxRepairIterations ||
			(outcomeRules[envelope.Outcome].attempted && used <= x.RepairIteration) ||
			(len(envelope.RepairAttempts) > 0 && envelope.RepairAttempts[0].Iteration != x.RepairIteration+1) {
			return errIterationMismatch
		}
	}

	if (envelope.RecordedBy == nil) != (x.RecordedBy == nil) || (envelope.RecordedBy != nil && *envelope.RecordedBy != *x.RecordedBy) {
		return errRecordedBy
	}

	if !envelope.Status.Terminal() {
		return errNotTerminal
	}

	return nil
}

// FailureRecord synthesizes the terminal record for a worker that produced no
// usable envelope. A cancelled step records cancellation; any other step
// outcome records worker-error. The event ID is derived from the operation
// and run attempt, so replaying the same failure is deduplicated. Reducers
// must not let a synthesized record replace a terminal event already
// committed for the same operation and run attempt.
func FailureRecord(expected Expected, cause error) Envelope {
	outcome := OutcomeWorkerError
	if expected.StepOutcome == StepCancelled {
		outcome = OutcomeCancelled
	}

	reason := "worker step outcome " + string(expected.StepOutcome)
	if expected.StepOutcome == "" {
		reason = "worker step outcome not reported"
	}

	if cause != nil {
		reason += ": " + cause.Error()
	}

	if expected.Kind == KindClassify {
		reason = ClassificationReason(outcome)
	}

	run := expected.Run
	iteration := 0

	if expected.Kind == KindRepair {
		iteration = min(max(expected.RepairIteration, 0), MaxRepairIterations)
	}

	occurredAt := expected.OccurredAt.UTC()
	if occurredAt.IsZero() {
		occurredAt = time.Now().UTC()
	}

	return Envelope{
		SchemaVersion:        SchemaVersion,
		EventID:              failureEventID(expected, outcome),
		OperationID:          expected.OperationID,
		Kind:                 expected.Kind,
		Run:                  &run,
		RecordedBy:           expected.RecordedBy,
		RepairIteration:      iteration,
		Status:               outcome.Status(),
		Outcome:              outcome,
		Reason:               Diagnostic(reason),
		OccurredAt:           occurredAt,
		Subject:              expected.Subject,
		OperatorRetryAllowed: expected.Kind != KindClassify,
		Lineage:              expected.Lineage,
		RequestID:            expected.RequestID,
		Intent:               expected.Intent,
	}
}

func failureEventID(expected Expected, outcome Outcome) string {
	sum := sha256.Sum256([]byte(strings.Join([]string{
		expected.OperationID,
		string(expected.Kind),
		expected.Run.Repository,
		expected.Run.Workflow,
		strconv.FormatInt(expected.Run.ID, 10),
		strconv.Itoa(expected.Run.Attempt),
		strconv.Itoa(expected.RepairIteration),
		string(outcome),
	}, "\x00")))

	return "evt-" + hex.EncodeToString(sum[:16])
}
