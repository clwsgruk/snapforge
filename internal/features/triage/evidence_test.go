package triage

import (
	"strings"
	"testing"

	"github.com/clwsgruk/snapforge/internal/harness"
)

func TestTransportContextRequiresContinuousProvenance(t *testing.T) {
	for _, tc := range []struct {
		name         string
		distance     int
		version      int
		gap, segment bool
		want         bool
	}{
		{
			name:     "legacy",
			distance: 1,
		},
		{
			name:     "adjacent",
			distance: 1,
			version:  EvidenceVersion,
			want:     true,
		},
		{
			name:     "49",
			distance: 49,
			version:  EvidenceVersion,
			want:     true,
		},
		{
			name:     "50",
			distance: 50,
			version:  EvidenceVersion,
			want:     true,
		},
		{
			name:     "51",
			distance: 51,
			version:  EvidenceVersion,
		},
		{
			name:     "gap",
			distance: 2,
			version:  EvidenceVersion,
			gap:      true,
		},
		{
			name:     "segment",
			distance: 2,
			version:  EvidenceVersion,
			segment:  true,
		},
	} {
		t.Run(tc.name, func(t *testing.T) {
			lines := []string{"curl -fsSL https://example.org"}

			for len(lines) < tc.distance {
				lines = append(lines, "neutral output")
			}

			lines = append(lines, "curl: (22) The requested URL returned error: 504")

			sources := contiguousSources(lines)
			if tc.gap {
				sources[len(sources)-1].Line += 100
			}

			if tc.segment {
				sources[len(sources)-1].Segment++
			}

			result, err := (transportClassifier{}).Classify(t.Context(), Input{
				Lines:           lines,
				LineSources:     sources,
				EvidenceVersion: tc.version,
			})
			if err != nil || result.Matched != tc.want {
				t.Fatalf("result=%+v err=%v", result, err)
			}
		})
	}
}

func TestRemoteSubmissionScope(t *testing.T) {
	for _, tc := range []struct {
		name  string
		lines []string
		want  bool
	}{
		{
			name:  "valid",
			lines: []string{"##[group]Run snapcraft remote-build --build-for=arm64", "2026-09-18T00:00:00Z ##[error]Build request failed"},
			want:  true,
		},
		{
			name:  "no-operation",
			lines: []string{"Build request failed"},
		},
		{
			name:  "unit-test",
			lines: []string{"snapcraft remote-build", "unit test failed: expected message Build request failed"},
		},
		{
			name:  "quoted-command",
			lines: []string{"echo snapcraft remote-build", "Build request failed"},
		},
		{
			name:  "unrelated-service",
			lines: []string{"other-service remote-build", "Build request failed"},
		},
		{
			name:  "prior-success",
			lines: []string{"snapcraft remote-build", "conclusion=success", "Build request failed"},
		},
		{
			name:  "new-operation",
			lines: []string{"snapcraft remote-build", "##[group]Run tests", "Build request failed"},
		},
		{
			name:  "specific-repository",
			lines: []string{"Could not find repository at path ~bot/bot-craft-remote-build/+git/snapcraft-example"},
			want:  true,
		},
		{
			name:  "quoted-repository",
			lines: []string{"test: Could not find repository at path ~bot/bot-craft-remote-build/+git/snapcraft-example"},
		},
	} {
		t.Run(tc.name, func(t *testing.T) {
			result, err := (remoteBuildRequestClassifier{}).Classify(t.Context(), Input{
				Lines:           tc.lines,
				LineSources:     contiguousSources(tc.lines),
				EvidenceVersion: EvidenceVersion,
			})
			if err != nil || result.Matched != tc.want {
				t.Fatalf("result=%+v err=%v", result, err)
			}
		})
	}
}

func TestPagesContextAndLegacyStandaloneDiagnostics(t *testing.T) {
	for _, path := range []string{".github/workflows/test-pages.yml", "docs/pages/test.yml", "pages.yml"} {
		result, err := (pagesStateClassifier{}).Classify(t.Context(), Input{
			WorkflowPath: path,
			Lines:        []string{"Deployment failed, try again later."},
		})
		if err != nil || result.Matched {
			t.Fatalf("path=%s result=%+v err=%v", path, result, err)
		}
	}

	lines := []string{"##[group]Run actions/deploy-pages@v4", "Deployment failed, try again later."}

	result, err := (pagesStateClassifier{}).Classify(t.Context(), Input{
		Lines:           lines,
		LineSources:     contiguousSources(lines),
		EvidenceVersion: EvidenceVersion,
	})
	if err != nil || !result.Matched {
		t.Fatalf("deployment operation result=%+v err=%v", result, err)
	}

	job := JobEvidence{
		ID:         "1",
		Conclusion: "failure",
		Complete:   true,
		Lines:      []string{"fatal: unable to access 'https://example.org': The requested URL returned error: 503"},
	}
	input := Input{Finding: harness.Finding{Repository: "example/repo"}}

	decision, _, err := New(Registry(), nil).ClassifyJobs(t.Context(), input, []JobEvidence{job}, true)
	if err != nil || !decision.Authoritative {
		t.Fatalf("legacy same-line decision=%+v err=%v", decision, err)
	}
}

func TestAgentEvidenceLabelsGapsAndAnnotations(t *testing.T) {
	input := Input{
		Lines: []string{"command", "diagnostic"},
		LineSources: []LineSource{{
			Line:    1,
			Segment: 1,
		}, {
			Line:    100,
			Segment: 2,
		}},
		EvidenceVersion: EvidenceVersion,
		Annotations:     []string{"platform message"},
	}
	text := strings.Join(agentEvidence(input), "\n")

	for _, want := range []string{"Omitted log range", "log line 100, operation 2", "[GitHub annotation] platform message"} {
		if !strings.Contains(text, want) {
			t.Fatalf("missing %q in %s", want, text)
		}
	}
}

func FuzzTransportCannotCrossGap(f *testing.F) {
	f.Add(uint16(1), uint16(2))
	f.Fuzz(func(t *testing.T, start, gap uint16) {
		input := Input{
			Lines: []string{
				"curl -f https://example.org",
				"curl: (22) The requested URL returned error: 504",
			},
			EvidenceVersion: EvidenceVersion,
			LineSources: []LineSource{
				{
					Line:    int(start) + 1,
					Segment: 1,
				},
				{
					Line:    int(start) + int(gap) + 3,
					Segment: 1,
				},
			},
		}

		result, err := (transportClassifier{}).Classify(t.Context(), input)
		if err != nil || result.Matched {
			t.Fatalf("crossed gap: %+v err=%v", result, err)
		}
	})
}
