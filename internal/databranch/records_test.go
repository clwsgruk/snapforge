package databranch

import (
	"bytes"
	"encoding/json"
	"errors"
	"testing"
	"time"

	"github.com/clwsgruk/snapforge/internal/operation"
	"hegel.dev/go/hegel"
)

func TestAuditRecordDecodingRejectsMalformedInput(t *testing.T) {
	t.Parallel()

	hegel.Test(t, func(ht *hegel.T) {
		id := hegel.Draw(ht, hegel.FromRegex(`evt-[a-z0-9]{1,20}`, true))
		audit := AuditRecord{SchemaVersion: RecordSchemaVersion, EventID: id, PayloadDigest: operation.PayloadDigest([]byte(id)), Entry: AuditEntry{EventID: id}}

		data, err := EncodeRecord(audit)
		if err != nil {
			ht.Fatal(err)
		}

		if got, err := DecodeAuditRecord(data); err != nil || got.EventID != id {
			ht.Fatalf("decode valid audit record: %+v, %v", got, err)
		}

		cut := hegel.Draw(ht, hegel.Integers(0, len(bytes.TrimSpace(data))-1))
		for name, malformed := range map[string][]byte{
			"truncated":      data[:cut],
			"unknown field":  append([]byte(`{"unexpected":true,`), data[1:]...),
			"trailing value": append(data, []byte(" {}")...),
			"invalid prefix": append([]byte{0}, hegel.Draw(ht, hegel.Binary(0, 512))...),
		} {
			if _, err := DecodeAuditRecord(malformed); !errors.Is(err, ErrInvalidRecord) {
				ht.Fatalf("%s: DecodeAuditRecord error = %v", name, err)
			}
		}
	})
}

func TestEventDigestIgnoresJSONFormatting(t *testing.T) {
	t.Parallel()

	event := operation.FailureRecord(operation.Expected{
		OperationID: "op-worker", Kind: operation.KindRepair, Run: operation.Run{Repository: "org/repo", Workflow: operation.MonitorWorkflow, ID: 42, Attempt: 1},
		OccurredAt: time.Unix(1700010000, 0).UTC(), StepOutcome: operation.StepFailure,
	}, nil)

	compact, err := json.Marshal(event)
	if err != nil {
		t.Fatal(err)
	}

	formatted, err := operation.Encode(event)
	if err != nil {
		t.Fatal(err)
	}

	decoded, err := operation.Decode(formatted)
	if err != nil {
		t.Fatal(err)
	}

	if got, err := EventDigest(decoded); err != nil || got != operation.PayloadDigest(compact) || got == operation.PayloadDigest(formatted) {
		t.Fatalf("event digest = %q, want hash of compact event, err = %v", got, err)
	}
}
