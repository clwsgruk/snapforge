package ledger

import (
	"encoding/json"
	"strings"
	"testing"
	"time"

	"github.com/clwsgruk/snapforge/internal/databranch"
	"github.com/clwsgruk/snapforge/internal/operation"
	"hegel.dev/go/hegel"
)

func TestRepairAttemptProjectionAndMonthlyStatsArePublishedOnce(t *testing.T) {
	t.Parallel()

	hegel.Test(t, func(ht *hegel.T) {
		tokens := hegel.Draw(ht, hegel.Integers[int64](0, 10_000))
		event := repairStatsFixture(tokens)
		state, change := applyChange(ht, testBase(), event)
		op := state.Operations[event.OperationID].Operation

		if len(op.Attempts) != 2 || op.Attempts[0].Status != databranch.AttemptRejected || op.Attempts[1].Status != databranch.AttemptNoPatch ||
			op.Attempts[0].FailedValidator != "github-workflow" || op.Attempts[0].Usage.InputTokens != tokens ||
			op.Attempts[0].StartedAt != event.RepairAttempts[0].StartedAt || len(op.Attempts[0].Evidence) != 1 {
			ht.Fatalf("unexpected repair projection: %+v", op.Attempts)
		}

		record := recordAt(change.Records, "stats/2026/11/")

		var stats RepairStatsRecord
		if err := json.Unmarshal(record.Content, &stats); err != nil {
			ht.Fatalf("monthly statistics: %v", err)
		}

		if stats.Run != *event.Run || len(stats.Attempts) != 2 || stats.Attempts[0].Agent.InputTokens != tokens ||
			stats.Attempts[0].Outcome != operation.RepairAttemptRejected || strings.Contains(string(record.Content), "actionlint rejected") {
			ht.Fatalf("unexpected monthly statistics: %s", record.Content)
		}

		_, replay := applyChange(ht, state, event)
		if !replay.Empty() {
			ht.Fatalf("repair replay wrote %d records", len(replay.Records))
		}

		phase := event
		phase.EventID = "evt-later-phase"
		phase.OccurredAt = phase.OccurredAt.Add(time.Second)
		phase.RepairAttempts = nil

		after, outcome := applyChange(ht, state, phase)
		if len(after.Operations[event.OperationID].Operation.Attempts) != 2 || recordAt(outcome.Records, "stats/").Path != "" {
			ht.Fatalf("later phase changed previous model statistics: %+v", outcome)
		}
	})
}

func repairStatsFixture(tokens int64) operation.Envelope {
	at := time.Date(2026, time.November, 30, 23, 59, 0, 0, time.UTC)
	run := operation.Run{Repository: "clwsgruk/snapforge", Workflow: "repair.yml", ID: 70, Attempt: 1}
	patch := "sha256:" + strings.Repeat("a", 64)

	return operation.Envelope{
		SchemaVersion: operation.SchemaVersion, EventID: "evt-repair-summary", OperationID: "op-repair-summary",
		Kind: operation.KindRepair, Run: &run, RepairIteration: 2, Status: operation.StatusFailed, Outcome: operation.OutcomeNoPatch,
		OccurredAt: at, Reason: "No patch", Subject: operation.Subject{Repository: "snapcrafters/project", FindingID: "finding-one"},
		Evidence: []operation.EvidenceRef{{
			Kind: "repair-attempts", Name: "repair-attempts-test", Digest: patch,
			RunID: run.ID, RunAttempt: run.Attempt, ExpiresAt: at.Add(time.Hour), Redacted: true,
		}},
		RepairAttempts: []operation.RepairAttemptSummary{
			{
				Iteration: 1, Outcome: operation.RepairAttemptRejected, Agent: operation.RepairAgentStats{Model: "provider/model", InputTokens: tokens},
				StartedAt: at.Add(-2 * time.Minute), CompletedAt: at.Add(-time.Minute), PatchDigest: patch,
				Validators: []operation.RepairValidatorSummary{{Name: "github-workflow", Status: "failed", Diagnostic: "actionlint rejected"}},
			},
			{
				Iteration: 2, Outcome: operation.RepairAttemptOutcome(operation.OutcomeNoPatch),
				StartedAt: at.Add(-time.Minute), CompletedAt: at,
			},
		},
	}
}

func TestRevisionCarriesForwardEvidenceWithoutCountingPredecessorUsageAgain(t *testing.T) {
	t.Parallel()

	hegel.Test(t, func(ht *hegel.T) {
		parent := repairStatsFixture(17)
		state, _ := applyChange(ht, testBase(), parent)
		iteration := parent.RepairAttempts[1]
		iteration.Iteration++
		iteration.Agent.InputTokens = hegel.Draw(ht, hegel.Integers[int64](0, 10_000))
		run := *parent.Run
		run.ID++
		child := operation.Envelope{
			SchemaVersion: operation.SchemaVersion, EventID: "evt-revision-summary", OperationID: "op-revision-summary",
			Kind: operation.KindRepair, Run: &run, RepairIteration: iteration.Iteration, Status: parent.Status, Outcome: parent.Outcome,
			Subject: parent.Subject, OccurredAt: parent.OccurredAt.Add(time.Second), Reason: parent.Reason,
			Lineage: operation.Lineage{ParentOperationID: parent.OperationID}, RepairAttempts: []operation.RepairAttemptSummary{iteration},
		}
		state, change := applyChange(ht, state, child)

		op := state.Operations[child.OperationID].Operation
		if len(op.Attempts) != 3 || op.Attempts[0].Usage.InputTokens != 17 || len(op.Attempts[0].Evidence) != 1 ||
			op.Attempts[2].Usage.InputTokens != iteration.Agent.InputTokens {
			ht.Fatalf("revision lost established attempts: %+v", op.Attempts)
		}

		record := recordAt(change.Records, "stats/2026/11/")

		var stats RepairStatsRecord
		if err := json.Unmarshal(record.Content, &stats); err != nil || len(stats.Attempts) != 1 || stats.Attempts[0].Iteration != 3 {
			ht.Fatalf("revision recounted predecessor stats: %s, %v", record.Content, err)
		}
	})
}
