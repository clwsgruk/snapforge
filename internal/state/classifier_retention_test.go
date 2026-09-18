package state

import (
	"encoding/json"
	"strings"
	"testing"
	"time"
)

func TestRedactClassificationDocumentsPreservesNumericMetadata(t *testing.T) {
	for _, kind := range []string{"classification-evidence", "repository_observation"} {
		t.Run(kind, func(t *testing.T) {
			store := newTestStore(t)
			original := json.RawMessage(`{"source":{"run_id":9007199254740993,"run_attempt":2},"unknown":9223372036854775807,"optional":null,"material_fingerprint":"original-fingerprint","lines":["private-line"],"nested":{"annotations":["private-annotation"],"failed_log_excerpt":"private-excerpt","failed_job_logs":["private-log"],"summary":"token=secret-value timeout"}}`)

			ref, err := store.CreateDocument(t.Context(), kind, "numeric", original)
			if err != nil {
				t.Fatalf("create document: %v", err)
			}

			before := time.Now().UTC().Add(time.Hour)

			count, err := store.RedactClassificationDocuments(t.Context(), before)
			if err != nil || count != 1 {
				t.Fatalf("retention count = %d, error = %v; want 1, nil", count, err)
			}

			var retained json.RawMessage
			if err := store.ReadDocument(t.Context(), ref, &retained); err != nil {
				t.Fatalf("read retained document: %v", err)
			}

			var fields map[string]json.RawMessage
			if err := json.Unmarshal(retained, &fields); err != nil {
				t.Fatalf("decode retained fields: %v", err)
			}

			for _, field := range []struct {
				name string
				want string
			}{
				{name: "source", want: `{"run_attempt":2,"run_id":9007199254740993}`},
				{name: "unknown", want: `9223372036854775807`},
				{name: "optional", want: `null`},
				{name: "material_fingerprint", want: `"original-fingerprint"`},
				{name: "analytics_input_expired", want: `true`},
			} {
				if got := string(fields[field.name]); got != field.want {
					t.Errorf("retained %s = %s, want %s", field.name, got, field.want)
				}
			}

			for _, discarded := range []string{"private-line", "private-annotation", "private-excerpt", "private-log", "secret-value"} {
				if strings.Contains(string(retained), discarded) {
					t.Errorf("retained sensitive input %q: %s", discarded, retained)
				}
			}

			if _, ok := fields["lines"]; ok {
				t.Error("retention kept expanded lines field")
			}

			var nested map[string]json.RawMessage
			if err := json.Unmarshal(fields["nested"], &nested); err != nil {
				t.Fatalf("decode retained nested fields: %v", err)
			}

			for _, field := range []string{"annotations", "failed_log_excerpt", "failed_job_logs"} {
				if _, ok := nested[field]; ok {
					t.Errorf("retention kept expanded %s field", field)
				}
			}

			if got := string(nested["summary"]); got != `"token=[redacted] timeout"` {
				t.Errorf("redacted summary = %s, want token redaction with matching excerpt", got)
			}

			if !strings.Contains(string(retained), "timeout") {
				t.Errorf("retention removed matching summary: %s", retained)
			}

			if _, ok := fields["absent"]; ok {
				t.Error("retention introduced absent field")
			}

			count, err = store.RedactClassificationDocuments(t.Context(), before)
			if err != nil || count != 0 {
				t.Fatalf("resume count = %d, error = %v; want 0, nil", count, err)
			}

			var resumed json.RawMessage
			if err := store.ReadDocument(t.Context(), ref, &resumed); err != nil {
				t.Fatalf("read resumed document: %v", err)
			}

			if string(resumed) != string(retained) {
				t.Error("resume changed an already expired document")
			}
		})
	}
}
