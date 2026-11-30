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

		if decoded.Measure != measure || decoded.EventID != event.EventID {
			ht.Fatalf("measurement = %+v, want %+v", decoded, event)
		}
	})
}
