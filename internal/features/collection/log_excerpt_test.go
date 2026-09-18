package collection

import (
	"encoding/json"
	"fmt"
	"strings"
	"testing"

	"github.com/clwsgruk/snapforge/internal/features/triage"
	"github.com/clwsgruk/snapforge/internal/harness"
)

func TestTrimmedEvidenceCannotBorrowSuccessfulOperation(t *testing.T) {
	lines := []string{"curl -fsSL https://example.org/earlier-success"}

	for range 100 {
		lines = append(lines, "neutral output")
	}

	lines = append(lines, "##[end-action outcome=success;conclusion=success]")

	for range 100 {
		lines = append(lines, "neutral output")
	}

	lines = append(lines, "curl: (22) The requested URL returned error: 504")

	for range 50 {
		lines = append(lines, "cleanup")
	}

	for _, limit := range []int{80, len(lines)} {
		excerpt := extractLog(strings.Join(lines, "\n"), limit)
		// Serialize through the actual observation wire fields, not copied test provenance.
		payload, err := json.Marshal(map[string]any{
			"id":                  "1",
			"conclusion":          "failure",
			"complete":            true,
			"lines":               excerpt.Lines,
			"line_sources":        excerpt.Sources,
			"evidence_version":    1,
			"omitted_diagnostics": excerpt.OmittedDiagnostics,
		})
		if err != nil {
			t.Fatalf("encode excerpt: %v", err)
		}

		var job triage.JobEvidence

		unmarshalErr := json.Unmarshal(payload, &job)
		if unmarshalErr != nil {
			t.Fatalf("decode excerpt: %v", unmarshalErr)
		}

		input := triage.Input{Finding: harness.Finding{Repository: "example/repo"}}
		service := triage.New(triage.Registry(), nil)

		result, _, err := service.ClassifyJobs(t.Context(), input, []triage.JobEvidence{job}, true)
		if err != nil || result.Authoritative {
			t.Fatalf("limit=%d result=%+v err=%v", limit, result, err)
		}
	}
}

func TestExcerptRetainsBoundaryAndOverflowMetadata(t *testing.T) {
	excerpt := extractLog("curl https://example.org\n\nconclusion=success\n##[group]Run build\nfailure", 80)
	if len(excerpt.Sources) != 4 || excerpt.Sources[1].Line != 3 || excerpt.Sources[2].Segment <= excerpt.Sources[1].Segment {
		t.Fatalf("excerpt=%+v", excerpt)
	}

	lines := []string{}

	for i := range 100 {
		lines = append(lines, fmt.Sprintf("source.cpp:%d:1: error: broken", i))
	}

	if excerpt := extractLog(strings.Join(lines, "\n"), 8); !excerpt.OmittedDiagnostics || len(excerpt.Lines) > 8 {
		t.Fatalf("overflow excerpt=%+v", excerpt)
	}
}

func FuzzExcerptPositionsAndBounds(f *testing.F) {
	f.Add("setup\n\n##[group]Run build\nmain.cpp:1:1: error: broken\ncleanup", uint8(8))
	f.Fuzz(func(t *testing.T, log string, budget uint8) {
		if len(log) > 100000 {
			t.Skip("bounded log seed")
		}

		excerpt := extractLog(log, int(budget))
		if len(excerpt.Lines) > int(budget) || len(excerpt.Lines) != len(excerpt.Sources) {
			t.Fatalf("invalid excerpt bounds: %+v", excerpt)
		}

		original := strings.Split(log, "\n")
		last := 0

		for i, source := range excerpt.Sources {
			if source.Line <= last || source.Line > len(original) || original[source.Line-1] != excerpt.Lines[i] {
				t.Fatalf("invalid original position: %+v", source)
			}

			last = source.Line
		}
	})
}
