package scan

import (
	"encoding/json"
	"slices"
	"strconv"
	"strings"
	"testing"

	"hegel.dev/go/hegel"

	"github.com/clwsgruk/snapforge/internal/observation"
	"github.com/clwsgruk/snapforge/internal/triage"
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

		input := triage.Input{Finding: observation.Finding{Repository: "example/repo"}}
		service := triage.New(triage.Registry(), nil)

		result, _, err := service.ClassifyJobs(t.Context(), input, []triage.JobEvidence{job}, true)
		if err != nil || result.Authoritative {
			t.Fatalf("limit=%d result=%+v err=%v", limit, result, err)
		}
	}
}

func TestFailureExcerptExpandsForCompleteTransientEvidence(t *testing.T) {
	for _, tc := range []struct {
		name       string
		failure    []string
		classifier string
		recovery   triage.RecoveryPolicy
		cancelled  bool
	}{
		{
			name:       "Sublime Merge BadRequest with cancelled sibling",
			failure:    []string{"snapcraft internal error: BadRequest()"},
			classifier: "snapcraft-bad-request",
			recovery:   triage.RecoverySnapcraftBadRequest,
			cancelled:  true,
		},
		{
			name: "Ruff generated repository push",
			failure: []string{
				"Git operation failed with: Could not push 'HEAD' to '***git.launchpad.net/~snapcrafters-bot/snapcrafters-bot-craft-remote-build/+git/snapcraft-ruff-5c78f158adcefe88f2b3b768c7f6efda' with refspec 'refs/heads/candidate:refs/heads/main' for the git repository in '/home/runner/.cache/snapcraft/remote-build/snapcraft-ruff-5c78f158adcefe88f2b3b768c7f6efda/repo'.",
			},
			classifier: "remote-build-push",
		},
		{
			name: "Android Studio incomplete clone",
			failure: []string{
				"Cloning into 'snapcraft-android-studio-canary-481de4b1877f8aafedf0056a6da2d762'...",
				"fatal: early EOF",
				"fatal: fetch-pack: invalid index-pack output",
			},
			classifier: "git-fetch-eof",
		},
	} {
		t.Run(tc.name, func(t *testing.T) {
			// Command echoes and package names contain diagnostic-looking words;
			// dropping them previously vetoed even a known terminal failure.
			lines := []string{}
			for range 150 {
				lines = append(lines, "echo 'Could not find build log'", "Setting up liberror-perl")
			}

			lines = append(lines, tc.failure...)

			lines = append(lines, "Could not find snap artefact 'example.snap'", "Process completed with exit code 1.")
			for range 50 {
				lines = append(lines, "Post job cleanup.")
			}

			log := strings.Join(lines, "\n")
			if !extractLog(log, 80).OmittedDiagnostics {
				t.Fatal("regression log did not overflow the original excerpt")
			}

			excerpt := extractFailureLog(log, 80)
			if excerpt.OmittedDiagnostics || len(excerpt.Lines) <= 80 {
				t.Fatalf("failure evidence was not expanded: %+v", excerpt)
			}

			sources := make([]triage.LineSource, len(excerpt.Sources))
			for index, source := range excerpt.Sources {
				sources[index] = triage.LineSource{Line: source.Line, Segment: source.Segment}
			}

			jobs := []triage.JobEvidence{{
				ID: "1", Conclusion: "failure", Complete: true,
				Lines: excerpt.Lines, LineSources: sources,
				EvidenceVersion: 1, OmittedDiagnostics: excerpt.OmittedDiagnostics,
			}}
			if tc.cancelled {
				jobs = append(jobs, triage.JobEvidence{
					ID: "2", Conclusion: "cancelled", Complete: true, EvidenceVersion: 1,
					Annotations: []string{
						`The strategy configuration was canceled because "release.arm64" failed`,
						"Process completed with exit code 1.",
						`"The ubuntu-latest label will migrate to Ubuntu 26 beginning October 19, 2026. For more information, see https://github.com/actions/runner-images/issues/14748"`,
					},
				})
			}

			decision, results, err := triage.New(triage.Registry(), nil).ClassifyJobs(t.Context(),
				triage.Input{Finding: observation.Finding{Repository: "example/repo"}}, jobs, true)
			if err != nil || !decision.Authoritative || decision.Disposition != observation.Transient ||
				decision.ClassifierID != tc.classifier || decision.Recovery != tc.recovery {
				t.Fatalf("decision=%+v err=%v", decision, err)
			}

			if tc.cancelled && results[1].ExcludedReason != "dependent-matrix-cancellation" {
				t.Fatalf("cancelled sibling participated: %+v", results[1])
			}
		})
	}
}

func TestFailureExcerptExpansionPreservesDiagnosticsUpToCap(t *testing.T) {
	hegel.Test(t, func(ht *hegel.T) {
		count := hegel.Draw(ht, hegel.SampledFrom([]int{4095, 4096, 4097, hegel.Draw(ht, hegel.Integers(1, 4200))}))

		lines := make([]string, count)
		for i := range lines {
			lines[i] = "source.cpp:1:1: error: broken " + strconv.Itoa(i)
		}

		budget := hegel.Draw(ht, hegel.Integers(8, 128))

		excerpt := extractFailureLog(strings.Join(lines, "\n"), budget)
		if excerpt.OmittedDiagnostics != (count > 4096) || len(excerpt.Lines) > 4096 {
			ht.Fatalf("%d diagnostics: retained %d, omitted=%v", count, len(excerpt.Lines), excerpt.OmittedDiagnostics)
		}

		if count <= 4096 && !slices.Equal(excerpt.Lines, lines) {
			ht.Fatalf("expansion lost diagnostics within limit: %d of %d retained", len(excerpt.Lines), count)
		}
	})
}

func TestExcerptPreservesOriginalPositionsAndBoundaries(t *testing.T) {
	hegel.Test(t, func(ht *hegel.T) {
		choices := []string{
			"", "  ", "repeated", "Command errors (if any): b''", "main.cpp:1:1: error: broken",
			"##[group]Run build", "conclusion=success", hegel.Draw(ht, hegel.FromRegex(`[^\n]{0,40}`, true)),
		}
		lines := hegel.Draw(ht, hegel.Lists(hegel.SampledFrom(choices)).MaxSize(64))
		budget := hegel.Draw(ht, hegel.Integers(0, len(lines)+1))
		excerpt := extractLog(strings.Join(lines, "\n"), budget)
		segments := make([]int, len(lines))
		segment, nonblank := 1, 0

		for i, line := range lines {
			if strings.Contains(strings.ToLower(line), "##[group]") {
				segment++
			}

			segments[i] = segment
			if strings.Contains(strings.ToLower(line), "conclusion=success") {
				segment++
			}

			if strings.TrimSpace(line) != "" {
				nonblank++
			}
		}

		if len(excerpt.Lines) != len(excerpt.Sources) || len(excerpt.Lines) > budget ||
			(nonblank <= budget && len(excerpt.Lines) != nonblank) ||
			(nonblank > 0 && budget > 0 && len(excerpt.Lines) == 0) {
			ht.Fatalf("invalid excerpt size: %d nonblank, budget %d, result %+v", nonblank, budget, excerpt)
		}

		last := 0
		for i, source := range excerpt.Sources {
			if source.Line <= last || source.Line > len(lines) || lines[source.Line-1] != excerpt.Lines[i] ||
				strings.TrimSpace(excerpt.Lines[i]) == "" || source.Segment != segments[source.Line-1] {
				ht.Fatalf("invalid position for %q: %+v in %q", excerpt.Lines[i], source, lines)
			}

			last = source.Line
		}
	})
}
