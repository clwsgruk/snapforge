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

func TestReleaseFailuresRequireRetainedCommandContext(t *testing.T) {
	for _, tc := range []struct {
		fixture, diagnostic, classifier string
	}{
		{"github-release-lookup-403", "##[error]Process completed with exit code 4.", "github-release-lookup-403"},
		{"github-release-selection-jenkins", "##[end-action id=__snapcrafters_ci.__run;outcome=failure", "github-release-selection"},
		{"github-release-selection-opentyrian", "##[end-action id=__snapcrafters_ci.__run;outcome=failure", "github-release-selection"},
	} {
		t.Run(tc.fixture, func(t *testing.T) {
			fixture := readClassificationReplay(t, "../../fixtures/triage/"+tc.fixture+".json")
			job := fixture.Jobs[0]
			lines := strings.Split(job.Log, "\n")
			start := slices.IndexFunc(lines, func(line string) bool { return strings.Contains(line, "##[group]Run # shellcheck") })

			end := slices.IndexFunc(lines, func(line string) bool { return strings.Contains(line, tc.diagnostic) })
			if start < 0 || end <= start {
				t.Fatalf("fixture lacks a complete shell command: start %d, end %d", start, end)
			}

			hegel.Test(t, func(ht *hegel.T) {
				padding := hegel.Draw(ht, hegel.Integers(0, 65))
				padded := slices.Concat(lines[:start+1], slices.Repeat([]string{"# comment"}, padding), lines[start+1:])
				job.Log = strings.Join(padded, "\n")
				service := New(replayGateway{jobs: []replayJob{job}, path: fixture.WorkflowPath})

				result := service.collectRepositoryResult(t.Context(), (Options{}).withDefaults(), triage.New(triage.Registry(), nil), "snapcrafters/example", "scan:fixture")
				if !result.Complete || len(result.Assessments) != 1 {
					ht.Fatalf("incomplete classification: %s", result.Error)
				}

				signal := result.Assessments[0].Classification

				distance := end - start + padding
				if signal.Authoritative != (distance <= 50) || (signal.Authoritative && signal.ClassifierID != tc.classifier) {
					ht.Fatalf("%d lines: classified as %s, authoritative %t", distance, signal.ClassifierID, signal.Authoritative)
				}
			})
		})
	}
}

func TestReleaseLookupRedactionPreservesReasonsToAbstain(t *testing.T) {
	const path = "../../fixtures/triage/github-release-lookup-403.json"

	for _, tc := range []struct {
		name   string
		update func(*replayJob)
	}{
		{"credential in URL", func(job *replayJob) {
			job.Log = strings.ReplaceAll(job.Log, "https://api.github.com/repos/", "https://user:private-fixture@api.github.com/repos/")
		}},
		{"explicit access denial in omitted setup", func(job *replayJob) {
			lines := strings.Split(job.Log, "\n")
			lines = slices.Insert(lines, 0, "403 Resource not accessible by integration. Authorization: Bearer private-fixture")
			job.Log = strings.Join(lines, "\n")
		}},
		{"SAML denial annotation", func(job *replayJob) {
			job.Annotations = []string{"SAML enforcement requires authorization. Authorization: Bearer private-fixture"}
		}},
	} {
		t.Run(tc.name, func(t *testing.T) {
			fixture := readClassificationReplay(t, path)
			tc.update(&fixture.Jobs[0])
			service := New(replayGateway{jobs: fixture.Jobs, path: fixture.WorkflowPath})

			result := service.collectRepositoryResult(t.Context(), (Options{}).withDefaults(), triage.New(triage.Registry(), nil), "snapcrafters/example", "scan:fixture")
			if len(result.Assessments) != 1 || !result.Complete || result.Assessments[0].Classification.Authoritative || result.Assessments[0].Classification.Disposition != observation.Unknown {
				t.Fatalf("denied lookup was admitted: %+v", result.Assessments)
			}

			raw, err := json.Marshal(result.Observation)
			if err != nil || strings.Contains(string(raw), "private-fixture") {
				t.Fatalf("failed to redact diagnostic: error=%v", err)
			}
		})
	}
}

func TestReleaseListQuerySurvivesOnlyPublicPagination(t *testing.T) {
	for _, size := range []string{"0", "1", "100", "101", "01", "00100"} {
		script := "curl https://api.github.com/repos/helm/helm/releases?per_page=" + size

		wantPreserved := size == "1" || size == "100"
		if got := redactedDiagnostic(script); (got == script) != wantPreserved {
			t.Errorf("page size %s redacted to %q", size, got)
		}
	}

	hegel.Test(t, func(ht *hegel.T) {
		page := hegel.Draw(ht, hegel.OneOf(hegel.Integers(1, 100), hegel.Integers(-1000, 1000)))
		query := "?per_page=" + strconv.Itoa(page)
		modifier := hegel.Draw(ht, hegel.SampledFrom([]string{"", "&token=private-fixture", "#private-fixture", "&per_page=5"}))
		url := "https://api.github.com/repos/helm/helm/releases" + query + modifier
		quote := hegel.Draw(ht, hegel.SampledFrom([]string{"", "'", `"`}))
		script := "TAG=$(curl -fsSL " + quote + url + quote + ")"
		safe := page >= 1 && page <= 100 && modifier == ""

		got := redactedDiagnostic(script)
		if redactedDiagnostic(got) != got || strings.Contains(got, "private-fixture") || (got == script) != safe {
			ht.Fatalf("redacted %q to %q; public pagination %t", script, got, safe)
		}
	})
}

func TestHelmReleaseListGatewayTimeoutRetainsRequest(t *testing.T) {
	fixture := readClassificationReplay(t, "../../fixtures/triage/github-release-list-stream-cancel.json")
	lines := strings.Split(fixture.Jobs[0].Log, "\n")

	i := slices.IndexFunc(lines, func(line string) bool { return strings.Contains(line, "curl: (92)") })
	if i < 0 || i+2 >= len(lines) {
		t.Fatal("missing stream diagnostic in the Helm job")
	}

	lines[i] = "curl: (22) The requested URL returned error: 504"
	lines[i+2] = "##[error]Process completed with exit code 22."
	fixture.Jobs[0].Log = strings.Join(slices.Delete(lines, i+1, i+2), "\n")
	fixture.Jobs[0].Annotations = []string{"Process completed with exit code 22."}
	service := New(replayGateway{jobs: fixture.Jobs, path: fixture.WorkflowPath})

	result := service.collectRepositoryResult(t.Context(), (Options{}).withDefaults(), triage.New(triage.Registry(), nil), "snapcrafters/example", "scan:fixture")
	if len(result.Assessments) != 1 || !result.Assessments[0].Classification.Authoritative || result.Assessments[0].Classification.ClassifierID != "external-transport" {
		t.Fatalf("release lookup 504: %+v", result.Assessments)
	}
}
