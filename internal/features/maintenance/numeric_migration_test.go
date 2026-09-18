package maintenance

import (
	"bytes"
	"encoding/json"
	"reflect"
	"slices"
	"testing"
	"time"

	"github.com/clwsgruk/snapforge/internal/classifierstats"
	"github.com/clwsgruk/snapforge/internal/features/triage"
	"github.com/clwsgruk/snapforge/internal/harness"
	"github.com/clwsgruk/snapforge/internal/state"
)

func TestHistoricalMigrationPreservesExactLargeSourceAndDefaults(t *testing.T) {
	for _, tc := range []struct {
		name         string
		detailFields string
		wantComplete bool
		wantReasons  []string
	}{
		{name: "explicit complete evidence", detailFields: `"evidence_complete":true,`, wantComplete: true, wantReasons: []string{"legacy-provenance-unavailable"}},
		{name: "missing completeness preserves historical default", wantReasons: []string{"run-acquisition-incomplete", "legacy-provenance-unavailable"}},
	} {
		t.Run(tc.name, func(t *testing.T) {
			store := newReplayStore(t)
			original := json.RawMessage(`{"material_fingerprint":"historical","optional":null,"failed_runs":[{"id":9007199254740993,"run_attempt":2,"head_sha":"original","details":{` + tc.detailFields + `"job_evidence":[{"id":"9007199254740997"}]}}]}`)

			ref, err := store.CreateDocument(t.Context(), "repository_observation", "numeric", original)
			if err != nil {
				t.Fatalf("create original observation: %v", err)
			}

			input := findingInput{Finding: harness.Finding{ID: "numeric", Repository: "snapcrafters/example"}, ObservationRef: ref}
			signal := triage.Signal{ClassifierID: "github-pages", Disposition: harness.Transient}
			assessment := classificationAssessment{
				Classification: classificationRecord(input, signal),
				Signal:         signal,
				Jobs: []triage.JobResult{{
					Job:     triage.JobEvidence{ID: "9007199254740997", Complete: true, Lines: []string{"legacy evidence"}},
					Matches: []triage.Match{{ClassifierID: "github-pages", Matched: true, Disposition: harness.Transient}},
				}},
			}

			assessmentRef, err := store.CreateDocument(t.Context(), "classification-evidence", assessment.Classification.ID, assessment)
			if err != nil {
				t.Fatalf("create historical assessment: %v", err)
			}
			// A newer observation with the same job ID is a candidate, but its
			// different reference cannot satisfy the original assessment digest.
			_, err = store.CreateDocument(t.Context(), "repository_observation", "newer", json.RawMessage(`{"failed_runs":[{"id":123,"run_attempt":3,"details":{"job_evidence":[{"id":"9007199254740997"}]}}]}`))
			if err != nil {
				t.Fatalf("create unrelated newer observation: %v", err)
			}

			service := &Service{store: store}
			bound := assessment

			found, err := service.bindHistoricalAssessment(t.Context(), &bound)
			if err != nil || !found {
				t.Fatalf("bind exact historical bytes: found=%t error=%v", found, err)
			}

			if bound.Source.RunID != 9007199254740993 || bound.Source.RunAttempt != 2 || bound.Source.HeadSHA != "original" || bound.Source.ObservationRef != ref || bound.Source.Complete != tc.wantComplete || bound.Source.CompletedAt != "" {
				t.Errorf("historical source/defaults changed: %+v", bound.Source)
			}

			for range 2 {
				done, err := service.MigrateClassifierHistory(t.Context())
				if err != nil || !done {
					t.Fatalf("migrate and resume: done=%t error=%v", done, err)
				}
			}

			watermark, err := store.ClassifierWatermark(t.Context())
			if err != nil {
				t.Fatalf("read migration watermark: %v", err)
			}

			page, err := store.ClassifierPage(t.Context(), classifierstats.Query{
				From:  time.Now().UTC().Add(-time.Hour).Format(time.RFC3339),
				To:    time.Now().UTC().Add(time.Hour).Format(time.RFC3339),
				AsOf:  watermark,
				Limit: 25,
			})
			if err != nil || len(page.Items) != 1 {
				t.Fatalf("migrated population: count=%d error=%v", len(page.Items), err)
			}

			row := page.Items[0]
			if row.Attempt.RunID != 9007199254740993 || row.Attempt.RunAttempt != 2 || row.PolicyRevision != "legacy-unknown" {
				t.Errorf("migrated exact identity/default policy changed: %+v", row)
			}

			if err := store.Close(); err != nil {
				t.Fatalf("close migrated store: %v", err)
			}

			reopened, err := state.New(store.Root())
			if err != nil {
				t.Fatalf("reopen migrated store: %v", err)
			}

			t.Cleanup(func() {
				if err := reopened.Close(); err != nil {
					t.Errorf("close reopened migrated store: %v", err)
				}
			})

			detail, err := reopened.ClassifierDetail(t.Context(), row.ID)
			if err != nil {
				t.Fatalf("read migrated evaluation: %v", err)
			}

			if detail.Evaluation.EvidenceRef != assessmentRef || detail.Evaluation.Complete || !slices.Equal(detail.Evaluation.IncompleteReasons, tc.wantReasons) {
				t.Errorf("migrated reference/completeness changed: %+v", detail.Evaluation)
			}

			var retained json.RawMessage
			if err := reopened.ReadDocument(t.Context(), ref, &retained); err != nil {
				t.Fatalf("read immutable observation after migration: %v", err)
			}

			if !bytes.Equal(retained, original) {
				t.Errorf("migration rewrote original bytes/fingerprint: %s", retained)
			}
		})
	}
}

func TestHistoricalObservationDecoderPreservesSyntaxAndFields(t *testing.T) {
	for _, tc := range []struct {
		name  string
		input string
		want  string
	}{
		{name: "exact large identity", input: `{"id":9007199254740993}`, want: `{"id":9007199254740993}`},
		{name: "explicit null and false", input: `{"complete":false,"optional":null}`, want: `{"complete":false,"optional":null}`},
		{name: "absent fields", input: `{}`, want: `{}`},
		{name: "null document", input: `null`, want: `null`},
		{name: "opaque exponent metadata", input: `{"metadata":1e400}`, want: `{"metadata":1e400}`},
		{name: "empty input"},
		{name: "malformed input", input: `{"id":1,`},
		{name: "trailing value", input: `{"id":1} {}`},
		{name: "trailing garbage", input: `{"id":1} x`},
		{name: "wrong document shape", input: `[]`},
	} {
		t.Run(tc.name, func(t *testing.T) {
			input := []byte(tc.input)
			original := bytes.Clone(input)
			value, err := decodeHistoricalObservation(input)

			if tc.want == "" {
				var baseline map[string]any

				baselineErr := json.Unmarshal(input, &baseline)
				if err == nil || baselineErr == nil || reflect.TypeOf(err) != reflect.TypeOf(baselineErr) {
					t.Fatalf("decode error = %T %v, want %T %v", err, err, baselineErr, baselineErr)
				}

				if err.Error() != baselineErr.Error() {
					t.Errorf("decode error = %q, want unwrapped %q", err, baselineErr)
				}
			} else {
				if err != nil {
					t.Fatalf("decode: %v", err)
				}

				encoded, err := json.Marshal(value)
				if err != nil {
					t.Fatalf("encode projection: %v", err)
				}

				if string(encoded) != tc.want {
					t.Errorf("projection = %s, want %s", encoded, tc.want)
				}
			}

			if !bytes.Equal(input, original) {
				t.Errorf("decode changed immutable input bytes: %s", input)
			}
		})
	}
}
