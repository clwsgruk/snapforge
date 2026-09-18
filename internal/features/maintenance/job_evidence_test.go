package maintenance

import (
	"bytes"
	"encoding/json"
	"slices"
	"testing"

	"github.com/clwsgruk/snapforge/internal/features/triage"
	"github.com/clwsgruk/snapforge/internal/harness"
	"github.com/clwsgruk/snapforge/internal/snapshot"
)

func TestHistoricalJobEvidenceProjection(t *testing.T) {
	for _, tc := range []struct {
		name     string
		complete bool
		jobs     string
	}{
		{name: "absent legacy provenance", complete: true, jobs: `[{"id":"9007199254740993","complete":true,"conclusion":"failure","lines":["snapcraft internal error: BadRequest()"]}]`},
		{name: "explicit legacy defaults", complete: true, jobs: `[{"id":"1","complete":true,"conclusion":"failure","lines":["snapcraft internal error: BadRequest()"],"annotations":[],"evidence_version":0,"line_sources":[],"omitted_diagnostics":false}]`},
		{name: "verified provenance", complete: true, jobs: `[{"id":"1","completed_at":"done","complete":true,"conclusion":"failure","lines":["snapcraft internal error: BadRequest()"],"evidence_version":1,"line_sources":[{"line":50,"segment":2}]}]`},
		{name: "enumeration incomplete", jobs: `[{"id":"1","complete":true,"conclusion":"failure","lines":["snapcraft internal error: BadRequest()"]}]`},
		{name: "job incomplete", complete: true, jobs: `[{"id":"1","complete":false,"conclusion":"failure","lines":["snapcraft internal error: BadRequest()"]}]`},
		{name: "omitted diagnostics", complete: true, jobs: `[{"id":"1","complete":true,"conclusion":"failure","lines":["snapcraft internal error: BadRequest()"],"evidence_version":1,"line_sources":[{"line":50,"segment":2}],"omitted_diagnostics":true}]`},
		{name: "unknown provenance", complete: true, jobs: `[{"id":"1","complete":true,"conclusion":"failure","lines":["snapcraft internal error: BadRequest()"],"evidence_version":9}]`},
		{name: "mixed known and unknown", complete: true, jobs: `[{"id":"1","complete":true,"conclusion":"failure","lines":["snapcraft internal error: BadRequest()"]},{"id":"2","complete":true,"conclusion":"failure","lines":["unknown failure"]}]`},
		{name: "annotation-only cancellation", complete: true, jobs: `[{"id":"1","complete":true,"conclusion":"cancelled","lines":[],"annotations":["The job was not acquired by Runner of type hosted even after multiple attempts"],"evidence_version":1,"line_sources":[]}]`},
		{name: "null evidence", jobs: `null`},
		{name: "empty evidence", complete: true, jobs: `[]`},
	} {
		t.Run(tc.name, func(t *testing.T) {
			raw := json.RawMessage(tc.jobs)
			original := bytes.Clone(raw)

			var baseline []triage.JobEvidence
			if err := json.Unmarshal(raw, &baseline); err != nil {
				t.Fatalf("decode historical triage input: %v", err)
			}

			acquired, err := snapshot.DecodeJobEvidence(raw)
			if err != nil {
				t.Fatalf("decode acquisition projection: %v", err)
			}

			projected := triageJobEvidence(acquired)
			if len(projected) != len(baseline) {
				t.Fatalf("projected job count = %d, want %d", len(projected), len(baseline))
			}

			before, err := json.Marshal(baseline)
			if err != nil {
				t.Fatalf("encode historical assessment input: %v", err)
			}

			after, err := json.Marshal(projected)
			if err != nil {
				t.Fatalf("encode projected assessment input: %v", err)
			}

			if !bytes.Equal(before, after) {
				t.Errorf("assessment encoding changed: before=%s after=%s", before, after)
			}

			input := triage.Input{Finding: harness.Finding{Repository: "snapcrafters/example"}}

			oldDecision, oldJobs, err := triage.New(triage.Registry(), nil).ClassifyJobs(t.Context(), input, baseline, tc.complete)
			if err != nil {
				t.Fatalf("classify historical input: %v", err)
			}

			decision, jobs, err := triage.New(triage.Registry(), nil).ClassifyJobs(t.Context(), input, projected, tc.complete)
			if err != nil {
				t.Fatalf("classify projected input: %v", err)
			}

			oldAssessment, err := json.Marshal(classificationAssessment{Signal: oldDecision, Jobs: oldJobs})
			if err != nil {
				t.Fatalf("encode historical result: %v", err)
			}

			assessment, err := json.Marshal(classificationAssessment{Signal: decision, Jobs: jobs})
			if err != nil {
				t.Fatalf("encode projected result: %v", err)
			}

			if !bytes.Equal(oldAssessment, assessment) {
				t.Errorf("journal assessment changed: before=%s after=%s", oldAssessment, assessment)
			}

			for i, job := range baseline {
				want := triage.IncompleteReasons(job, tc.complete)
				if got := triage.IncompleteReasons(projected[i], tc.complete); !slices.Equal(got, want) {
					t.Errorf("job %d completeness reasons = %v, want %v", i, got, want)
				}
			}

			if !bytes.Equal(original, raw) {
				t.Error("historical absent or explicit fields were modified")
			}
		})
	}
}

func TestTriageJobEvidencePreservesSlicePresenceAndIsolation(t *testing.T) {
	if triageJobEvidence(nil) != nil {
		t.Error("nil acquisition became an empty assessment slice")
	}

	if got := triageJobEvidence([]snapshot.JobEvidence{}); got == nil || len(got) != 0 {
		t.Errorf("empty acquisition slice = %v, want non-nil empty", got)
	}

	input := []snapshot.JobEvidence{
		{ID: "1", Lines: []string{"line"}, Annotations: []string{"annotation"}, LineSources: []snapshot.LogLineSource{{Line: 50, Segment: 2}}},
		{ID: "2", Lines: []string{}, Annotations: []string{}, LineSources: []snapshot.LogLineSource{}},
		{ID: "3"},
	}

	projected := triageJobEvidence(input)
	if len(projected) != 3 {
		t.Fatalf("projection count = %d, want 3", len(projected))
	}

	if projected[1].Lines == nil || projected[1].Annotations == nil || projected[1].LineSources == nil {
		t.Errorf("explicit empty fields became nil: %+v", projected[1])
	}

	if projected[2].Lines != nil || projected[2].Annotations != nil || projected[2].LineSources != nil {
		t.Errorf("absent fields became explicit empty: %+v", projected[2])
	}

	projected[0].Lines[0] = "changed"
	projected[0].Annotations[0] = "changed"

	projected[0].LineSources[0].Line = 99
	if input[0].Lines[0] != "line" || input[0].Annotations[0] != "annotation" || input[0].LineSources[0].Line != 50 {
		t.Errorf("assessment mutation changed acquisition: %+v", input[0])
	}
}
