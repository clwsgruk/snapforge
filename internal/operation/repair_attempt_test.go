package operation

import (
	"encoding/json"
	"testing"
	"time"

	"hegel.dev/go/hegel"
)

func TestRepairAttemptSummaryRequiresWorkerAndContiguousBoundIterations(t *testing.T) {
	t.Parallel()

	hegel.Test(t, func(ht *hegel.T) {
		at := time.Date(2026, time.November, 30, 23, 59, 0, 0, time.UTC)
		iteration := hegel.Draw(ht, hegel.Integers[int](1, MaxRepairIterations))
		tokens := hegel.Draw(ht, hegel.Integers[int64](0, 100_000))
		run := Run{Repository: "clwsgruk/snapforge", Workflow: MonitorWorkflow, ID: 73, Attempt: 1}

		envelope := Envelope{
			SchemaVersion: SchemaVersion, EventID: "evt-repair-summary", OperationID: "op-repair-summary",
			Kind: KindRepair, Run: &run, RepairIteration: iteration, Status: StatusFailed, Outcome: OutcomeNoPatch, OccurredAt: at,
			RepairAttempts: []RepairAttemptSummary{{
				Iteration: iteration, Outcome: RepairAttemptOutcome(OutcomeNoPatch),
				StartedAt: at.Add(-time.Second), CompletedAt: at,
				Agent: RepairAgentStats{Model: "provider/model", InputTokens: tokens},
			}},
		}
		if err := envelope.Validate(); err != nil {
			ht.Fatalf("valid repair summary: %v", err)
		}

		data, err := json.Marshal(envelope)
		if err != nil {
			ht.Fatalf("encode repair summary: %v", err)
		}

		expected := Expected{OperationID: envelope.OperationID, Kind: KindRepair, Run: run, RepairIteration: iteration - 1}
		if _, err := Normalize(data, expected); err != nil {
			ht.Fatalf("normalize repair summary: %v", err)
		}

		if iteration > 1 {
			expected.RepairIteration--
			if _, err := Normalize(data, expected); err == nil {
				ht.Fatalf("normalizer accepted evidence omitting a dispatched iteration")
			}
		}

		switch hegel.Draw(ht, hegel.Integers(0, 6)) {
		case 0:
			envelope.RepairAttempts[0].Iteration++
		case 1:
			envelope.RepairAttempts[0].Agent.InputTokens = -tokens - 1
		case 2:
			envelope.RepairAttempts[0].Agent.Model = "token=ghp_abcdefghijklmnopqrstuvwxyz0123456789"
		case 3:
			envelope.RepairAttempts[0].CompletedAt = at.Add(time.Second)
		case 4:
			envelope.Kind, envelope.Outcome, envelope.Status, envelope.RepairIteration = KindMeasure, OutcomeWorkerError, StatusFailed, 0
		case 5:
			recorder := Run{Repository: run.Repository, Workflow: MaintenanceWorkflow, ID: 77, Attempt: 1}
			envelope.RecordedBy, envelope.Outcome, envelope.Status, envelope.RecoveryPhase = &recorder, OutcomeUnknown, StatusUnknown, RecoveryRepair
		case 6:
			envelope.RepairAttempts = []RepairAttemptSummary{}
		}

		if err := envelope.Validate(); err == nil {
			ht.Fatalf("invalid repair summary accepted: %+v", envelope)
		}
	})
}

func TestNoChangeReceiptRequiresExplainedCleanAttempt(t *testing.T) {
	hegel.Test(t, func(ht *hegel.T) {
		at := time.Now().UTC()
		run := Run{Repository: "clwsgruk/snapforge", Workflow: MonitorWorkflow, ID: 10, Attempt: 1}

		e := Envelope{SchemaVersion: SchemaVersion, EventID: "evt-repair", OperationID: "op-repair", Kind: KindRepair, Run: &run, RepairIteration: 1, Status: StatusSkipped, Outcome: OutcomeNoChange, OccurredAt: at, Reason: "Already repaired", RepairAttempts: []RepairAttemptSummary{{Iteration: 1, Outcome: RepairAttemptOutcome(OutcomeNoChange), StartedAt: at, CompletedAt: at}}}
		if err := e.Validate(); err != nil {
			ht.Fatal(err)
		}

		switch hegel.Draw(ht, hegel.Integers(0, 3)) {
		case 0:
			e.Reason = ""
		case 1:
			e.RepairAttempts = nil
		case 2:
			e.RepairAttempts[0].PatchDigest = PayloadDigest([]byte("patch"))
		case 3:
			e.OperatorRetryAllowed = true
		}

		if err := e.Validate(); err == nil {
			ht.Fatalf("accepted contradictory no-change receipt: %+v", e)
		}
	})
}
