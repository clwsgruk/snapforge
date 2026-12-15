package triage

import (
	"fmt"
	"slices"
	"strings"
	"testing"

	"hegel.dev/go/hegel"

	"github.com/clwsgruk/snapforge/internal/observation"
)

func TestContextRequiresContinuousProvenance(t *testing.T) {
	hegel.Test(t, func(ht *hegel.T) {
		kind := hegel.Draw(ht, hegel.SampledFrom([]string{"external-transport", "git-fetch-eof", "launchpad-archive-unavailable"}))

		minimum := 1
		if kind != "external-transport" {
			minimum = 2
		}

		distance := hegel.Draw(ht, hegel.SampledFrom([]int{minimum, 49, 50, 51, hegel.Draw(ht, hegel.Integers(minimum, 64))}))

		lines := make([]string, distance+1)
		for i := range lines {
			lines[i] = "neutral output"
		}

		lines[0], lines[distance] = "curl -fsSL https://example.org", "curl: (22) The requested URL returned error: 504"
		if kind == "git-fetch-eof" {
			lines[0], lines[distance-1], lines[distance] = "Cloning into 'example'...", "fatal: early EOF", "fatal: fetch-pack: invalid index-pack output"
		}

		if kind == "launchpad-archive-unavailable" {
			url := fmt.Sprintf("http://ftpmaster.internal/ubuntu/pool/main/p/pkg/pkg_%d_arm64.deb", hegel.Draw(ht, hegel.Integers(0, 1_000_000)))
			lines[0] = archiveRequestLog("http://ftpmaster.internal/ubuntu/pool/main/t/tool/tool_1_arm64.deb", 200)
			lines[distance-1], lines[distance] = archiveRequestLog(url, 407), "Failed to fetch package from "+url+"."
		}

		input := Input{
			Finding: observation.Finding{Repository: "example/repo"},
			Lines:   lines, LineSources: contiguousSources(lines), EvidenceVersion: EvidenceVersion,
		}

		start := hegel.Draw(ht, hegel.Integers(0, 65535))
		for i := range input.LineSources {
			input.LineSources[i].Line += start
		}

		cut := hegel.Draw(ht, hegel.Integers(1, max(1, distance-2)))

		interruption := hegel.Draw(ht, hegel.SampledFrom([]string{"continuous", "gap", "new segment", "success", "annotation", "reordered", "unknown version"}))
		switch interruption {
		case "gap":
			gap := hegel.Draw(ht, hegel.Integers(1, 65535))
			for i := cut; i <= distance; i++ {
				input.LineSources[i].Line += gap
			}
		case "new segment":
			for i := cut; i <= distance; i++ {
				input.LineSources[i].Segment++
			}
		case "success":
			input.Lines[cut] = "conclusion=success"
		case "annotation":
			input.Annotations = []string{input.Lines[0]}
			input.Lines[0] = "neutral output"
		case "reordered":
			lines[0], lines[distance] = lines[distance], lines[0]
		case "unknown version":
			input.EvidenceVersion = hegel.Draw(ht, hegel.SampledFrom([]int{0, 2}))
		}

		_, matches, err := New(Registry(), nil).classifyRules(t.Context(), input)

		matched := slices.ContainsFunc(matches, func(m Match) bool { return m.ClassifierID == kind })
		if err != nil || matched != (distance <= 50 && interruption == "continuous") {
			ht.Fatalf("%s distance %d, %s: matches=%+v, err=%v", kind, distance, interruption, matches, err)
		}
	})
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

func TestPagesDiagnosisRequiresDeploymentContext(t *testing.T) {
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

func TestMatchEvidenceReferencesRepeatedSourcePositions(t *testing.T) {
	hegel.Test(t, func(ht *hegel.T) {
		const diagnostic = "snapcraft internal error: ServerError()"

		before := hegel.Draw(ht, hegel.Integers(1, 100))
		logs := hegel.Draw(ht, hegel.Lists(hegel.Booleans()).MaxSize(10))
		annotations := hegel.Draw(ht, hegel.Lists(hegel.Booleans()).MaxSize(10))
		input := Input{Finding: observation.Finding{Repository: "example/repo"}, EvidenceVersion: EvidenceVersion}

		var want []EvidenceReference

		for i, matches := range append(logs, true) {
			text := "progress"
			if matches {
				text = diagnostic

				want = append(want, EvidenceReference{Kind: "log", Line: before + i, Segment: 2})
			}

			input.Lines = append(input.Lines, text)
			input.LineSources = append(input.LineSources, LineSource{Line: before + i, Segment: 2})
		}

		for i, matches := range annotations {
			text := "message"
			if matches {
				text = diagnostic

				want = append(want, EvidenceReference{Kind: "annotation", Annotation: i + 1})
			}

			input.Annotations = append(input.Annotations, text)
		}

		_, matches, err := New(Registry(), nil).classifyRules(t.Context(), input)
		if err != nil || len(matches) != 1 || !slices.Equal(matches[0].EvidenceReferences, want) {
			ht.Fatalf("matches=%+v want references=%+v err=%v", matches, want, err)
		}
	})
}

func archiveRequestLog(url string, status int) string {
	return fmt.Sprintf(`2026-12-05T00:03:08Z [05/Dec/2026:00:00:27 +0000] "GET %s HTTP/1.1" %d 1508 "-" "Debian APT-HTTP/1.3 (2.8.4) non-interactive"`, url, status)
}

func TestLaunchpadProxyDenialBindsFailedPackageAndArchive(t *testing.T) {
	const url = "http://ftpmaster.internal/ubuntu/pool/universe/libg/libgav1/libgav1-1_arm64.deb"

	for _, tc := range []struct {
		first, denied, failed string
		code                  int
		want                  bool
	}{
		{url, url, url, 407, true},
		{url, url, strings.ToUpper(url), 407, false},
		{url, url + "x", url, 407, false},
		{url, url, url, 404, false},
		{url, url, url, 200, false},
		{strings.Replace(url, "ftpmaster.internal", "archive.example", 1), url, url, 407, false},
	} {
		lines := []string{archiveRequestLog(tc.first, 200), archiveRequestLog(tc.denied, tc.code), "Failed to fetch package from " + tc.failed + "."}
		input := Input{Lines: lines, LineSources: contiguousSources(lines), EvidenceVersion: EvidenceVersion}

		match, err := (launchpadArchiveClassifier{}).Classify(t.Context(), input)
		if err != nil || match.Matched != tc.want || tc.want && !slices.Equal(match.Evidence, lines) {
			t.Fatalf("archive evidence %v: %+v, %v", tc, match, err)
		}
	}
}

func TestGNUMirrorConnectionTimeoutScope(t *testing.T) {
	hegel.Test(t, func(ht *hegel.T) {
		duration := hegel.Draw(ht, hegel.Integers[int64](1, 1<<62))
		prefix := hegel.Draw(ht, hegel.SampledFrom([]string{"", "##[error]", "2026-12-05T18:34:27.6841986Z "}))

		line := fmt.Sprintf("%scurl: (28) Failed to connect to ftp.gnu.org port 443 after %d ms: Could not connect to server", prefix, duration)
		for _, nearMiss := range []string{
			strings.Replace(line, "ftp.gnu.org", "localhost", 1), strings.Replace(line, "ftp.gnu.org", "ftp.gnu.org.example", 1),
			strings.Replace(line, "443", "80", 1), strings.Replace(line, "(28)", "(7)", 1),
			line + " in our documentation", "echo " + line, strings.Replace(line, "Could not connect to server", "Connection refused", 1),
		} {
			match, err := (transportClassifier{}).Classify(t.Context(), Input{Lines: []string{nearMiss}})
			if err != nil || match.Matched {
				ht.Fatalf("matched %q: %+v, %v", nearMiss, match, err)
			}
		}

		match, err := (transportClassifier{}).Classify(t.Context(), Input{Lines: []string{line}})
		if err != nil || match.Disposition != observation.Transient || !slices.Equal(match.Evidence, []string{line}) {
			ht.Fatalf("timeout %q: %+v, %v", line, match, err)
		}
	})
}
