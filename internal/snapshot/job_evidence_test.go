package snapshot

import (
	"bytes"
	"encoding/json"
	"errors"
	"slices"
	"strings"
	"testing"
)

func TestJobEvidenceCanonicalWire(t *testing.T) {
	for _, tc := range []struct {
		name string
		job  JobEvidence
		want string
	}{
		{
			name: "zero fields remain explicit",
			want: `{"annotations":null,"complete":false,"completed_at":"","conclusion":"","evidence_version":0,"id":"","line_sources":null,"lines":null,"name":"","omitted_diagnostics":false,"url":""}`,
		},
		{
			name: "empty arrays and large string identity",
			job: JobEvidence{
				ID: "9007199254740993", Complete: true, EvidenceVersion: 1,
				Lines: []string{}, Annotations: []string{}, LineSources: []LogLineSource{},
			},
			want: `{"annotations":[],"complete":true,"completed_at":"","conclusion":"","evidence_version":1,"id":"9007199254740993","line_sources":[],"lines":[],"name":"","omitted_diagnostics":false,"url":""}`,
		},
		{
			name: "attributed diagnostics",
			job: JobEvidence{
				ID: "1", Name: "build", URL: "job", Conclusion: "failure", CompletedAt: "done",
				Lines: []string{"failed"}, Annotations: []string{"runner"}, Complete: true,
				EvidenceVersion: 1, LineSources: []LogLineSource{{Line: 50, Segment: 2}}, OmittedDiagnostics: true,
			},
			want: `{"annotations":["runner"],"complete":true,"completed_at":"done","conclusion":"failure","evidence_version":1,"id":"1","line_sources":[{"line":50,"segment":2}],"lines":["failed"],"name":"build","omitted_diagnostics":true,"url":"job"}`,
		},
	} {
		t.Run(tc.name, func(t *testing.T) {
			got, err := json.Marshal(tc.job)
			if err != nil {
				t.Fatalf("encode collected job: %v", err)
			}

			if string(got) != tc.want {
				t.Errorf("collection bytes = %s, want %s", got, tc.want)
			}
		})
	}
}

func TestDecodeJobEvidenceHistoricalShapes(t *testing.T) {
	for _, tc := range []struct {
		name      string
		value     any
		wantNil   bool
		wantCount int
		wantID    string
	}{
		{name: "absent", wantNil: true},
		{name: "null", value: json.RawMessage(`null`), wantNil: true},
		{name: "typed nil", value: []JobEvidence(nil), wantNil: true},
		{name: "empty dynamic", value: []any{}},
		{name: "empty typed", value: []JobEvidence{}},
		{name: "legacy fields absent", value: json.RawMessage(`[{"id":"9007199254740993","complete":true,"extra":"retained in original"}]`), wantCount: 1, wantID: "9007199254740993"},
		{name: "explicit defaults", value: json.RawMessage(`[{"id":"1","evidence_version":0,"omitted_diagnostics":false,"lines":[],"line_sources":null}]`), wantCount: 1, wantID: "1"},
		{name: "typed current", value: []JobEvidence{{ID: "1"}}, wantCount: 1, wantID: "1"},
	} {
		t.Run(tc.name, func(t *testing.T) {
			original, err := json.Marshal(tc.value)
			if err != nil {
				t.Fatalf("encode original fixture: %v", err)
			}

			jobs, err := DecodeJobEvidence(tc.value)
			if err != nil {
				t.Fatalf("decode historical jobs: %v", err)
			}

			if (jobs == nil) != tc.wantNil {
				t.Errorf("nil jobs = %t, want %t", jobs == nil, tc.wantNil)
			}

			if len(jobs) != tc.wantCount {
				t.Fatalf("job count = %d, want %d", len(jobs), tc.wantCount)
			}

			if len(jobs) > 0 && jobs[0].ID != tc.wantID {
				t.Errorf("job identity = %q, want %q", jobs[0].ID, tc.wantID)
			}

			after, err := json.Marshal(tc.value)
			if err != nil {
				t.Fatalf("encode original after projection: %v", err)
			}

			if !bytes.Equal(original, after) {
				t.Errorf("historical fields changed: before=%s after=%s", original, after)
			}
		})
	}
}

func TestDecodeJobEvidenceRejectsIncompatibleShapes(t *testing.T) {
	for _, tc := range []struct {
		name  string
		value any
	}{
		{name: "numeric job identity", value: json.RawMessage(`[{"id":9007199254740993}]`)},
		{name: "wrong completeness", value: json.RawMessage(`[{"complete":"true"}]`)},
		{name: "wrong list shape", value: map[string]any{"id": "1"}},
	} {
		t.Run(tc.name, func(t *testing.T) {
			_, err := DecodeJobEvidence(tc.value)

			mismatch, ok := errors.AsType[*json.UnmarshalTypeError](err)
			if !ok {
				t.Errorf("decode error = %v, want JSON type mismatch", err)
			}

			cause := errors.Unwrap(err)
			if errors.Unwrap(cause) != nil || !errors.Is(cause, mismatch) {
				t.Errorf("historical raw cause = %v, want one wrapper around %v", cause, mismatch)
			}

			if err == nil || !strings.HasPrefix(err.Error(), "decode job evidence: ") {
				t.Errorf("live decode context = %v", err)
			}
		})
	}

	_, err := DecodeJobEvidence(func() {})

	unsupported, ok := errors.AsType[*json.UnsupportedTypeError](err)
	if !ok {
		t.Errorf("encode error = %v, want unsupported JSON type", err)
	}

	cause := errors.Unwrap(err)
	if errors.Unwrap(cause) != nil || !errors.Is(cause, unsupported) {
		t.Errorf("historical raw encode cause = %v, want %v", cause, unsupported)
	}

	if err == nil || !strings.HasPrefix(err.Error(), "encode job evidence: ") {
		t.Errorf("live encode context = %v", err)
	}
}

func TestDecodeJobEvidencePreservesExplicitSlices(t *testing.T) {
	jobs, err := DecodeJobEvidence(json.RawMessage(`[{"id":"1","lines":[],"annotations":null,"line_sources":[{"line":50,"segment":2}]}]`))
	if err != nil || len(jobs) != 1 {
		t.Fatalf("decode slice fixture: jobs=%v err=%v", jobs, err)
	}

	if jobs[0].Lines == nil || jobs[0].Annotations != nil {
		t.Errorf("slice presence changed: %+v", jobs[0])
	}

	if !slices.Equal(jobs[0].LineSources, []LogLineSource{{Line: 50, Segment: 2}}) {
		t.Errorf("source positions = %v", jobs[0].LineSources)
	}
}
