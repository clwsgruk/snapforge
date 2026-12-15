package operation

import (
	"bytes"
	"encoding/json"
	"errors"
	"strings"
	"testing"

	"hegel.dev/go/hegel"
)

// TestNormalizeKeepsBoundTerminalEnvelopes checks that a valid terminal
// envelope matching its dispatch is returned unchanged, whatever the worker
// step outcome.
func TestNormalizeKeepsBoundTerminalEnvelopes(t *testing.T) {
	t.Parallel()

	hegel.Test(t, func(ht *hegel.T) {
		envelope := drawEnvelope(ht, true)
		data := mustEncode(ht, envelope)

		got, err := Normalize(data, expectedFor(ht, envelope))
		if err != nil {
			ht.Fatalf("Normalize(%s): %v", data, err)
		}

		if !bytes.Equal(mustEncode(ht, got), data) {
			ht.Fatalf("Normalize rewrote a bound envelope: %+v", got)
		}
	})
}

type bindingMutation struct {
	name   string
	mutate func(*hegel.T, *Envelope, Expected)
}

func differentIdentifier(ht *hegel.T, current string) string {
	return hegel.Draw(ht, hegel.Filter(identifiers, func(v string) bool { return v != current }))
}

// bindingMutations each change one field the reporter binds independently of
// the worker output.
var bindingMutations = []bindingMutation{
	{name: "operation", mutate: func(ht *hegel.T, e *Envelope, _ Expected) { e.OperationID = differentIdentifier(ht, e.OperationID) }},
	{name: "run repository", mutate: func(ht *hegel.T, e *Envelope, _ Expected) {
		e.Run.Repository = hegel.Draw(ht, hegel.Filter(repositories, func(v string) bool { return v != e.Run.Repository }))
	}},
	{name: "run workflow", mutate: func(ht *hegel.T, e *Envelope, _ Expected) {
		e.Run.Workflow = hegel.Draw(ht, hegel.Filter(workflows, func(v string) bool { return v != e.Run.Workflow }))
	}},
	{name: "run ID", mutate: func(ht *hegel.T, e *Envelope, _ Expected) {
		e.Run.ID = hegel.Draw(ht, hegel.Filter(hegel.Integers[int64](1, 1<<53), func(v int64) bool { return v != e.Run.ID }))
	}},
	{name: "run attempt", mutate: func(ht *hegel.T, e *Envelope, _ Expected) {
		e.Run.Attempt = hegel.Draw(ht, hegel.Filter(hegel.Integers(1, 9), func(v int) bool { return v != e.Run.Attempt }))
	}},
	{name: "subject repository", mutate: func(ht *hegel.T, e *Envelope, _ Expected) {
		e.Subject.Repository = hegel.Draw(ht, hegel.Filter(repositories, func(v string) bool { return v != e.Subject.Repository }))
	}},
	{name: "subject finding", mutate: func(ht *hegel.T, e *Envelope, _ Expected) {
		e.Subject.FindingID = differentIdentifier(ht, e.Subject.FindingID)
	}},
	{name: "subject proposal", mutate: func(ht *hegel.T, e *Envelope, _ Expected) {
		e.Subject.ProposalID = differentIdentifier(ht, e.Subject.ProposalID)
	}},
	{name: "subject action", mutate: func(ht *hegel.T, e *Envelope, _ Expected) {
		e.Subject.ActionID = differentIdentifier(ht, e.Subject.ActionID)
	}},
	{name: "parent operation", mutate: func(ht *hegel.T, e *Envelope, _ Expected) {
		e.Lineage.ParentOperationID = hegel.Draw(ht, hegel.Filter(identifiers, func(v string) bool { return v != e.Lineage.ParentOperationID && v != e.OperationID }))
	}},
	{name: "retry of", mutate: func(ht *hegel.T, e *Envelope, _ Expected) {
		e.Lineage.RetryOf = hegel.Draw(ht, hegel.Filter(identifiers, func(v string) bool { return v != e.Lineage.RetryOf && v != e.OperationID }))
	}},
	{name: "request", mutate: func(ht *hegel.T, e *Envelope, _ Expected) { e.RequestID = differentIdentifier(ht, e.RequestID) }},
	{name: "recorded by", mutate: func(ht *hegel.T, e *Envelope, _ Expected) {
		if e.RecordedBy != nil && hegel.Draw(ht, hegel.Booleans()) {
			e.RecordedBy = nil

			return
		}

		recorder := drawRun(ht)
		if e.RecordedBy != nil {
			ht.Assume(recorder != *e.RecordedBy)
		}

		e.RecordedBy = &recorder
	}},
	{name: "non-terminal status", mutate: func(ht *hegel.T, e *Envelope, _ Expected) {
		e.Status = hegel.Draw(ht, hegel.SampledFrom([]Status{StatusPending, StatusRunning}))
		e.Outcome, e.OperatorRetryAllowed = "", false
	}},
	{name: "iteration rollback", mutate: func(ht *hegel.T, e *Envelope, x Expected) {
		ht.Assume(e.Kind == KindRepair && x.RepairIteration > 0 && e.Outcome != OutcomeValidationExhausted)
		e.RepairIteration = hegel.Draw(ht, hegel.Integers(0, x.RepairIteration-1))
		ht.Assume(!outcomeRules[e.Outcome].attempted || e.RepairIteration >= 1)
	}},
	{name: "attempted outcome without a new iteration", mutate: func(ht *hegel.T, e *Envelope, x Expected) {
		ht.Assume(e.Kind == KindRepair && x.RepairIteration > 0)
		e.Outcome = hegel.Draw(ht, hegel.SampledFrom([]Outcome{OutcomeValidated, OutcomeNoPatch}))
		e.Status, e.OperatorRetryAllowed, e.RepairIteration = e.Outcome.Status(), false, x.RepairIteration
	}},
}

// TestNormalizeRejectsAnyBindingMismatch checks that changing any bound field
// of a valid envelope yields only a failure record for the expected dispatch.
func TestNormalizeRejectsAnyBindingMismatch(t *testing.T) {
	t.Parallel()

	hegel.Test(t, func(ht *hegel.T) {
		envelope := drawEnvelope(ht, true)
		expected := expectedFor(ht, envelope)
		mutation := hegel.Draw(ht, hegel.SampledFrom(bindingMutations))
		ht.Note("mutation: " + mutation.name)
		mutation.mutate(ht, &envelope, expected)

		got, err := Normalize(mustEncode(ht, envelope), expected)
		if err == nil {
			ht.Fatalf("Normalize accepted a changed %s", mutation.name)
		}

		assertFailureRecord(ht, got, expected)
	})
}

// TestNormalizeRejectsNonTerminalResults checks that pending and running
// worker output cannot be admitted as the operation's terminal result.
func TestNormalizeRejectsNonTerminalResults(t *testing.T) {
	t.Parallel()

	hegel.Test(t, func(ht *hegel.T) {
		envelope := drawEnvelope(ht, true)
		expected := expectedFor(ht, envelope)

		for _, status := range []Status{StatusPending, StatusRunning} {
			envelope.ScanResult, envelope.RepairAttempts = nil, nil
			envelope.Status, envelope.Outcome, envelope.OperatorRetryAllowed = status, "", false

			got, err := Normalize(mustEncode(ht, envelope), expected)
			if !errors.Is(err, errNotTerminal) {
				ht.Fatalf("Normalize accepted status %q: error = %v, want errNotTerminal", status, err)
			}

			assertFailureRecord(ht, got, expected)
		}
	})
}

// TestNormalizeRejectsIterationRollback checks non-attempted repair outcomes
// independently of the new-attempt rule: a worker cannot move the dispatched
// iteration budget backwards.
func TestNormalizeRejectsIterationRollback(t *testing.T) {
	t.Parallel()

	hegel.Test(t, func(ht *hegel.T) {
		envelope := drawEnvelope(ht, true)
		outcome := hegel.Draw(ht, hegel.SampledFrom(outcomesWhere(func(o Outcome, rule outcomeRule) bool {
			return o.permits(KindRepair) && !rule.attempted
		})))
		dispatched := hegel.Draw(ht, hegel.Integers(1, MaxRepairIterations))
		envelope.Kind, envelope.Outcome, envelope.Status = KindRepair, outcome, outcome.Status()
		envelope.ScanResult, envelope.Measure, envelope.RepairAttempts = nil, nil, nil
		envelope.OperatorRetryAllowed, envelope.RepairIteration = false, dispatched

		if err := envelope.Validate(); err != nil {
			ht.Fatalf("generated repair envelope is invalid: %v", err)
		}

		expected := expectedFor(ht, envelope)
		expected.RepairIteration = dispatched

		for used := range dispatched {
			envelope.RepairIteration = used

			got, err := Normalize(mustEncode(ht, envelope), expected)
			if !errors.Is(err, errIterationMismatch) {
				ht.Fatalf("Normalize accepted iteration rollback %d -> %d: error = %v, want errIterationMismatch", dispatched, used, err)
			}

			assertFailureRecord(ht, got, expected)
		}
	})
}

// TestNormalizeNeverStagesUnboundOutput checks that arbitrary worker output,
// including valid envelopes for another dispatch, can only become a staging
// candidate when it is bound to the expected dispatch.
func TestNormalizeNeverStagesUnboundOutput(t *testing.T) {
	t.Parallel()

	hegel.Test(t, func(ht *hegel.T) {
		expected := expectedFor(ht, drawEnvelope(ht, true))

		var data []byte
		if hegel.Draw(ht, hegel.Booleans()) {
			data = mustEncode(ht, drawEnvelope(ht, true))
		} else {
			data = hegel.Draw(ht, hegel.Binary(0, 256))
		}

		got, err := Normalize(data, expected)
		if err != nil {
			assertFailureRecord(ht, got, expected)

			return
		}

		if got.EligibleForStaging() && expected.check(got) != nil {
			ht.Fatalf("unbound output %+v is eligible for staging", got)
		}
	})
}

func assertFailureRecord(ht *hegel.T, got Envelope, expected Expected) {
	if err := got.Validate(); err != nil {
		ht.Fatalf("failure record is invalid: %v", err)
	}

	want := OutcomeWorkerError
	if expected.StepOutcome == StepCancelled {
		want = OutcomeCancelled
	}

	wantRetry := expected.Kind != KindClassify
	if got.Outcome != want || got.OperatorRetryAllowed != wantRetry || got.EligibleForStaging() || len(got.Evidence) != 0 {
		ht.Fatalf("failure record = %s retry=%t evidence=%d, want %s retry=%t without evidence", got.Outcome, got.OperatorRetryAllowed, len(got.Evidence), want, wantRetry)
	}

	if got.OperationID != expected.OperationID || got.Kind != expected.Kind || *got.Run != expected.Run ||
		got.Subject != expected.Subject || got.Lineage != expected.Lineage || got.RequestID != expected.RequestID {
		ht.Fatalf("failure record binding %+v does not match the dispatch %+v", got, expected)
	}
}

// causeError is a worker failure with generated text.
type causeError string

func (e causeError) Error() string { return string(e) }

// TestFailureRecordProperties checks that failure records are valid, redacted,
// typed by the step outcome and identified only by operation and run attempt.
func TestFailureRecordProperties(t *testing.T) {
	t.Parallel()

	hegel.Test(t, func(ht *hegel.T) {
		var envelope Envelope
		if hegel.Draw(ht, hegel.Booleans()) {
			envelope = drawClassificationEnvelope(ht)
		} else {
			envelope = drawEnvelope(ht, true)
		}

		expected := expectedFor(ht, envelope)
		text, secret := drawSecret(ht)
		first := FailureRecord(expected, causeError(hegel.Draw(ht, hegel.Text().MaxSize(40))+" "+text))
		second := FailureRecord(expected, nil)

		assertFailureRecord(ht, first, expected)

		if strings.Contains(first.Reason, secret) {
			ht.Fatalf("failure reason %q leaks the cause's credential", first.Reason)
		}

		if first.EventID != second.EventID {
			ht.Fatalf("event IDs differ for one run attempt: %s, %s", first.EventID, second.EventID)
		}

		rerun := expected
		rerun.Run.Attempt++

		if FailureRecord(rerun, nil).EventID == first.EventID {
			ht.Fatal("a rerun attempt reused the failure event ID")
		}
	})
}

// A revision cannot claim validation for a round already spent by its predecessor.
func TestRegressionR4RevisionMustUseANewIteration(t *testing.T) {
	t.Parallel()

	envelope := testEnvelope(t)
	envelope.RepairIteration = 2
	expected := Expected{OperationID: envelope.OperationID, Kind: KindRepair, Run: *envelope.Run, RepairIteration: 2, StepOutcome: StepSuccess}

	data, err := json.Marshal(envelope)
	if err != nil {
		t.Fatalf("encode envelope: %v", err)
	}

	if _, err := Normalize(data, expected); !errors.Is(err, errIterationMismatch) {
		t.Fatalf("Normalize() error = %v, want %v", err, errIterationMismatch)
	}
}
