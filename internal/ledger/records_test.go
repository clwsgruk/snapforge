package ledger

import (
	"bytes"
	"encoding/json"
	"errors"
	"strings"
	"testing"
	"time"

	"github.com/clwsgruk/snapforge/internal/operation"
	"hegel.dev/go/hegel"
)

func recordAt(records []Record, prefix string) Record {
	for _, record := range records {
		if strings.HasPrefix(record.Path, prefix) {
			return record
		}
	}

	return Record{}
}

func TestAuditRecordDecodingRejectsMalformedInput(t *testing.T) {
	t.Parallel()

	hegel.Test(t, func(ht *hegel.T) {
		batch, _ := testScanEvents(42, "snapcrafters/repository", time.Unix(1_700_000_000, 0).UTC(), nil)
		_, change := applyChange(ht, testBase(), batch)

		record := recordAt(change.Records, "audit/")
		if record.Path == "" {
			ht.Fatal("reduction did not produce an audit record")
		}

		if _, err := DecodeAuditRecord(record.Content); err != nil {
			ht.Fatalf("valid audit record rejected: %v", err)
		}

		var malformed []byte

		switch hegel.Draw(ht, hegel.Integers(0, 3)) {
		case 0:
			malformed = bytes.TrimSpace(record.Content)

			malformed = malformed[:len(malformed)-1] // Remove the outer closing brace, never just trailing whitespace.
			if json.Valid(malformed) {
				ht.Fatal("truncation fixture is unexpectedly valid JSON")
			}
		case 1:
			malformed = append([]byte(`{"unexpected":true,`), record.Content[1:]...)
		case 2:
			malformed = append(append([]byte{}, record.Content...), []byte(" {}")...)
		case 3:
			malformed = hegel.Draw(ht, hegel.Binary(0, 512))
		}

		if _, err := DecodeAuditRecord(malformed); !errors.Is(err, ErrInvalidRecord) {
			ht.Fatalf("DecodeAuditRecord() error = %v, want ErrInvalidRecord", err)
		}
	})
}

func TestEventDigestSurvivesJSONFormatting(t *testing.T) {
	t.Parallel()

	hegel.Test(t, func(ht *hegel.T) {
		batch, _ := testScanEvents(42, "snapcrafters/repository", time.Unix(1_700_000_000, 0).UTC(), nil)

		encoded, err := json.MarshalIndent(batch, "", "  ")
		if err != nil {
			ht.Fatalf("marshal envelope: %v", err)
		}

		decoded, err := operation.Decode(append(encoded, '\n'))
		if err != nil {
			ht.Fatalf("Decode(): %v", err)
		}

		first, err := EventDigest(batch)
		if err != nil {
			ht.Fatalf("EventDigest(): %v", err)
		}

		second, err := EventDigest(decoded)
		if err != nil {
			ht.Fatalf("EventDigest() after round trip: %v", err)
		}

		if first != second {
			ht.Fatalf("digest changed across formatting: %q then %q", first, second)
		}
	})
}

func TestMeasurementIsRecordedInMonthlyStats(t *testing.T) {
	t.Parallel()

	hegel.Test(t, func(ht *hegel.T) {
		run := operation.Run{Repository: "clwsgruk/snapforge", Workflow: "measure.yml", ID: 42, Attempt: 1}
		measure := operation.Measure{
			TreeBytes:                 hegel.Draw(ht, hegel.Integers[int64](0, 1<<40)),
			DashboardBytes:            hegel.Draw(ht, hegel.Integers[int64](0, 1<<30)),
			ReachableHistoryBytes:     hegel.Draw(ht, hegel.Integers[int64](0, 1<<40)),
			WeeklyGrowthBytes:         hegel.Draw(ht, hegel.Integers[int64](0, 1<<30)),
			FileCount:                 hegel.Draw(ht, hegel.Integers[int64](0, 1<<20)),
			CommitCount:               hegel.Draw(ht, hegel.Integers[int64](0, 1<<20)),
			SnapshotFetchMilliseconds: hegel.Draw(ht, hegel.Integers[int64](0, 60_000)),
		}
		event := operation.Envelope{
			SchemaVersion: operation.SchemaVersion, EventID: "evt-measure-42", OperationID: "op-measure-42",
			Kind: operation.KindMeasure, Run: &run, Status: operation.StatusSucceeded, Outcome: operation.OutcomeCompleted,
			OccurredAt: time.Date(2026, 11, 30, 0, 0, 0, 0, time.UTC), Measure: &measure,
		}
		_, change := applyChange(ht, testBase(), event)

		record := recordAt(change.Records, "stats/2026/11/")
		if record.Path == "" {
			ht.Fatal("measurement did not produce a monthly stats record")
		}

		var decoded MeasurementRecord
		if err := decodeRecord(record.Content, &decoded); err != nil {
			ht.Fatalf("decode measurement: %v", err)
		}

		if decoded.Measure != measure || decoded.EventID != event.EventID || !decoded.MeasuredAt.Equal(event.OccurredAt) {
			ht.Fatalf("measurement = %+v, want %+v", decoded, event)
		}

		latest := change.Dashboard.LatestMeasurement
		if latest == nil || latest.Measure != measure || !latest.MeasuredAt.Equal(event.OccurredAt) ||
			latest.SnapshotOverLimit != measure.SnapshotOverThreshold() || latest.HistoryOverLimit != measure.HistoryOverThreshold() {
			ht.Fatalf("dashboard measurement = %+v, want %+v", latest, measure)
		}
	})
}

func TestMeasurementProjectionDoesNotRegressOrCrossTerminalProtection(t *testing.T) {
	t.Parallel()

	hegel.Test(t, func(ht *hegel.T) {
		run := operation.Run{Repository: "clwsgruk/snapforge", Workflow: "measure.yml", ID: 42, Attempt: 1}
		measure := operation.Measure{TreeBytes: 100, DashboardBytes: 50, ReachableHistoryBytes: 500, WeeklyGrowthBytes: 25, FileCount: 2, CommitCount: 3}
		event := operation.Envelope{
			SchemaVersion: operation.SchemaVersion, EventID: "evt-measure-new", OperationID: "op-measure-42", Kind: operation.KindMeasure,
			Run: &run, Status: operation.StatusSucceeded, Outcome: operation.OutcomeCompleted, OccurredAt: time.Date(2026, 11, 30, 0, 0, 0, 0, time.UTC), Measure: &measure,
		}
		state, _ := applyChange(ht, testBase(), event)

		olderMeasure := operation.Measure{TreeBytes: 1, DashboardBytes: 1, ReachableHistoryBytes: 2, FileCount: 1, CommitCount: 1}
		olderRun := operation.Run{Repository: run.Repository, Workflow: run.Workflow, ID: 41, Attempt: 1}
		older := operation.Envelope{
			SchemaVersion: operation.SchemaVersion, EventID: "evt-measure-old", OperationID: "op-measure-41", Kind: operation.KindMeasure,
			Run: &olderRun, Status: operation.StatusSucceeded, Outcome: operation.OutcomeCompleted, OccurredAt: event.OccurredAt.Add(-7 * 24 * time.Hour), Measure: &olderMeasure,
		}

		state, olderChange := applyChange(ht, state, older)
		if olderChange.Dashboard.LatestMeasurement.Measure != measure {
			ht.Fatal("older stats record replaced the latest dashboard measurement")
		}

		if recordAt(olderChange.Records, "stats/").Path == "" {
			ht.Fatal("older measurement was not retained in permanent stats")
		}

		lateMeasure := operation.Measure{TreeBytes: 999, DashboardBytes: 999, ReachableHistoryBytes: 999}
		late := event
		laterAttempt := run
		laterAttempt.Attempt = 2
		late.Run = &laterAttempt
		late.EventID = "evt-measure-late"
		late.OccurredAt = event.OccurredAt.Add(time.Hour)
		late.Measure = &lateMeasure

		_, lateChange := applyChange(ht, state, late)
		if lateChange.Dashboard.LatestMeasurement.Measure != measure {
			ht.Fatal("a second terminal event replaced the committed measurement")
		}

		if recordAt(lateChange.Records, "stats/").Path != "" {
			ht.Fatal("a terminal-protected duplicate created a second stats record")
		}
	})
}

func TestSuccessfulMeasurementRetryReplacesFailedAttempt(t *testing.T) {
	t.Parallel()

	hegel.Test(t, func(ht *hegel.T) {
		run := operation.Run{Repository: "clwsgruk/snapforge", Workflow: "measure.yml", ID: 42, Attempt: 1}
		started := time.Date(2026, 11, 30, 0, 0, 0, 0, time.UTC)
		failed := operation.FailureRecord(operation.Expected{
			OperationID: "op-measure-42", Kind: operation.KindMeasure, Run: run, OccurredAt: started, StepOutcome: operation.StepFailure,
		}, nil)

		state, first := applyChange(ht, testBase(), failed)
		if first.Dashboard.LatestMeasurement != nil || recordAt(first.Records, "stats/").Path != "" {
			ht.Fatal("failed measurement created a stats record")
		}

		run.Attempt = hegel.Draw(ht, hegel.Integers(2, 10))
		measure := operation.Measure{TreeBytes: 100, DashboardBytes: 50, ReachableHistoryBytes: 500, WeeklyGrowthBytes: 25, FileCount: 2, CommitCount: 3}
		retry := operation.Envelope{
			SchemaVersion: operation.SchemaVersion, EventID: "evt-measure-retry", OperationID: failed.OperationID,
			Kind: operation.KindMeasure, Run: &run, Status: operation.StatusSucceeded, Outcome: operation.OutcomeCompleted,
			OccurredAt: started.Add(time.Hour), Measure: &measure,
		}

		_, change := applyChange(ht, state, retry)

		projected := change.Dashboard.Operations[0]
		if projected.Status != operation.StatusSucceeded || projected.Outcome != operation.OutcomeCompleted {
			ht.Fatalf("measurement retry did not resolve the failed operation: %+v", projected)
		}

		if latest := change.Dashboard.LatestMeasurement; latest == nil || latest.Measure != measure || recordAt(change.Records, "stats/").Path == "" {
			ht.Fatalf("successful retry did not record permanent and dashboard stats: %+v", change)
		}
	})
}
