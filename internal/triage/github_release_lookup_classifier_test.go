package triage

import (
	"slices"
	"strconv"
	"strings"
	"testing"

	"github.com/clwsgruk/snapforge/internal/observation"
	"github.com/clwsgruk/snapforge/internal/operation"
	"hegel.dev/go/hegel"
)

const (
	updateWorkflow = ".github/workflows/sync-version-with-upstream.yml"
	cpodEndpoint   = "https://api.github.com/repos/z-------------/CPod/releases/latest"
	lookupShell    = "shell: /usr/bin/bash --noprofile --norc -e -o pipefail {0}"
)

func lookupInput(script, shell string) Input {
	lines := []string{"##[group]Run " + strings.SplitN(script, "\n", 2)[0]}
	lines = append(lines, strings.Split(script, "\n")...)
	lines = append(lines, shell, "##[endgroup]", releaseForbidden, "##[error]Process completed with exit code 4.")

	return Input{
		Finding:      observation.Finding{Repository: "snapcrafters/cumulonimbus"},
		WorkflowPath: updateWorkflow, JobConclusion: "failure", EvidenceVersion: EvidenceVersion,
		Lines: lines, LineSources: contiguousSources(lines),
	}
}

func TestReleaseLookupBindsLiteralEndpoint(t *testing.T) {
	hegel.Test(t, func(ht *hegel.T) {
		owner := hegel.Draw(ht, hegel.FromRegex(`[a-z0-9][a-z0-9-]{0,38}`, true))
		repo := hegel.Draw(ht, hegel.FromRegex(`[A-Za-z0-9][A-Za-z0-9._-]{0,60}`, true))
		endpoint := "https://api.github.com/repos/" + owner + "/" + repo + "/releases/latest"
		flags := hegel.Draw(ht, hegel.SampledFrom([]string{"--fail --location --show-error", "-fsSL", "--fail-with-body -X GET"}))
		operand := hegel.Draw(ht, hegel.SampledFrom([]string{endpoint, "'" + endpoint + "'", `"` + endpoint + `"`}))
		request := "curl " + flags + " " + operand

		evidence := []string{request}

		if hegel.Draw(ht, hegel.Booleans()) {
			name := hegel.Draw(ht, hegel.FromRegex(`[A-Za-z_][A-Za-z0-9_]{0,20}`, true))
			assignment := name + "=" + operand
			request = `TAG=$(curl ` + flags + ` "${` + name + `}" | jq -r '.tag_name')`
			evidence = []string{assignment, request}
		}

		input := lookupInput(strings.Join(evidence, "\n"), lookupShell)
		path := hegel.Draw(ht, hegel.SampledFrom([]string{"sync-version-with-upstream", "sync-upstream", "sync-version"}))
		ext := hegel.Draw(ht, hegel.SampledFrom([]string{".yml", ".yaml"}))
		input.WorkflowPath = ".github/workflows/" + path + ext

		m, err := (githubReleaseLookupClassifier{}).Classify(t.Context(), input)

		want := append(slices.Clone(evidence), releaseForbidden, "##[error]Process completed with exit code 4.")
		if err != nil || !m.Matched || m.Disposition != observation.Transient || m.Recovery != RecoveryOrdinary || !slices.Equal(m.Evidence, want) {
			ht.Fatalf("release lookup %v: match=%+v err=%v", input, m, err)
		}
	})
}

func TestReleaseLookupRequiresContinuousFailingOperation(t *testing.T) {
	hegel.Test(t, func(ht *hegel.T) {
		gap := hegel.Draw(ht, hegel.Integers(0, 100))
		missing := hegel.Draw(ht, hegel.Integers(0, 5))
		segments := hegel.Draw(ht, hegel.Booleans())

		input := lookupInput("curl -f "+cpodEndpoint, lookupShell)
		for i := missing + 1; i < len(input.LineSources); i++ {
			input.LineSources[i].Line += gap
			if segments {
				input.LineSources[i].Segment++
			}
		}

		m, err := (githubReleaseLookupClassifier{}).Classify(t.Context(), input)

		want := missing+1 == len(input.Lines) || gap == 0 && !segments
		if err != nil || m.Matched != want {
			ht.Fatalf("gap %d after %d, boundary=%t: match=%+v err=%v", gap, missing, segments, m, err)
		}
	})
}

func TestReleaseLookupCannotBorrowFromEarlierRunGroup(t *testing.T) {
	hegel.Test(t, func(ht *hegel.T) {
		binding := "API=" + cpodEndpoint
		lookup := `curl -fsSL "$API"`
		earlier := lookupInput(binding+"\n"+lookup, lookupShell)
		failing := hegel.Draw(ht, hegel.SampledFrom([]string{lookup, "exit 1", "curl -f https://example.com", "echo " + cpodEndpoint}))
		input := lookupInput(failing, lookupShell)
		gap := hegel.Draw(ht, hegel.Integers(0, 80))
		output := slices.Concat(earlier.Lines[:len(earlier.Lines)-2], slices.Repeat([]string{"ordinary output"}, gap))
		input.Lines = slices.Concat(output, input.Lines)

		input.LineSources = contiguousSources(input.Lines)
		for i := len(output); i < len(input.LineSources); i++ {
			input.LineSources[i].Segment++
		}

		m, err := (githubReleaseLookupClassifier{}).Classify(t.Context(), input)
		if err != nil || m.Matched {
			ht.Fatalf("earlier lookup followed by %q: match=%+v err=%v", failing, m, err)
		}
	})
}

func TestReleaseLookupRejectsAmbiguousScripts(t *testing.T) {
	request := "curl -fsSL " + cpodEndpoint
	for _, tc := range []struct{ name, script string }{
		{"unrelated host", strings.Replace(request, "api.github.com", "api.github.com.example.org", 1)},
		{"unrelated path", strings.Replace(request, "releases/latest", "actions/runs", 1)},
		{"HTTP", strings.Replace(request, "https:", "http:", 1)},
		{"push", "curl -fsSL -X POST " + cpodEndpoint},
		{"upload", "curl -fsSL -T artifact " + cpodEndpoint},
		{"two requests", request + "\ncurl -fsS https://example.com"},
		{"unknown helper", request + "\n./check-upstream"},
		{"reassigned variable", "API=" + cpodEndpoint + "\nAPI=https://example.org\ncurl -f \"$API\""},
		{"different variable", "API=" + cpodEndpoint + "\ncurl -f \"$OTHER\""},
		{"computed endpoint", "API=$(cat source)\ncurl -f \"$API\""},
		{"unknown command before local filter", request + "\n./another-request\nsort -V"},
		{"extra strict-mode argument", "set -euo pipefail extra\n" + request},
		{"alternate recipe check", "grep -q version: remote-config\n" + request},
		{"shell option changed", "set -euo pipefail\nset +e\n" + request},
		{"local filter runs helper", request + " | sort --compress-program=helper"},
		{"another curl in local pipeline", request + " | jq . | curl -T - https://example.org"},
		{"ignored failed lookup", request + " || exit 0"},
		{"conditional fallback", request + " || :\nexit 1"},
		{"nested fallback", "TAG=$(" + request + " || :)\nexit 1"},
		{"negated", "! " + request},
		{"background", request + " &\nexit 1"},
		{"conditional", "if " + request + "; then :; fi\nexit 1"},
		{"function", "curl() { :; }\n" + request},
		{"quoted request", "echo '" + request + "'"},
		{"undeclared second request", "curl -f " + cpodEndpoint + " https://example.org"},
		{"URL credentials", strings.Replace(request, "api.github.com", "user@api.github.com", 1)},
		{"dot-directory URL", strings.Replace(request, "/CPod/", "/./", 1)},
		{"parent-directory URL", strings.Replace(request, "/CPod/", "/../", 1)},
		{"unused GET", request + " -X"},
		{"query parameters", request + "?another=request"},
		{"earlier success", request + "\n##[end-action outcome=success;conclusion=success]\n##[group]Run exit 1\nexit 1"},
	} {
		t.Run(tc.name, func(t *testing.T) {
			input := lookupInput(tc.script, lookupShell)

			m, err := (githubReleaseLookupClassifier{}).Classify(t.Context(), input)
			if err != nil || m.Matched {
				t.Fatalf("classified ambiguous script: %+v, %v", m, err)
			}
		})
	}
}

func TestReleaseLookupRequiresFailureEvidence(t *testing.T) {
	request := "curl -fsSL " + cpodEndpoint

	for _, tc := range []struct {
		name   string
		change func(*Input)
	}{
		{"unrecognized workflow", func(in *Input) { in.WorkflowPath = ".github/workflows/random-update.yml" }},
		{"cancelled job", func(in *Input) { in.JobConclusion = "cancelled" }},
		{"historical flat logs", func(in *Input) { in.EvidenceVersion = 0 }},
		{"missing line origins", func(in *Input) { in.LineSources = nil }},
		{"permission annotation", func(in *Input) { in.Annotations = []string{"Resource not accessible by integration"} }},
		{"missing workflow token", func(in *Input) { in.Annotations = []string{"Input required and not supplied: token"} }},
		{"GitHub credential prompt", func(in *Input) {
			in.Annotations = []string{"could not read Username for 'https://github.com': terminal prompts disabled"}
		}},
		{"explicit SSO", func(in *Input) {
			in.Lines = append(in.Lines, "SAML SSO authorization required")
			in.LineSources = contiguousSources(in.Lines)
		}},
		{"no fail-fast", func(in *Input) { *in = lookupInput(request, "shell: /bin/bash {0}") }},
		{"masked pipeline", func(in *Input) { *in = lookupInput(request+" | jq -r .tag_name", "shell: /bin/bash -e {0}") }},
		{"failure after successful operation", func(in *Input) { in.Lines[4] = "##[end-action outcome=success;conclusion=success]" }},
		{"bare 403", func(in *Input) { in.Lines = []string{releaseForbidden}; in.LineSources = contiguousSources(in.Lines) }},
		{"caption only", func(in *Input) { in.Lines[1] = "exit 1" }},
	} {
		t.Run(tc.name, func(t *testing.T) {
			in := lookupInput(request, lookupShell)
			tc.change(&in)

			m, err := (githubReleaseLookupClassifier{}).Classify(t.Context(), in)
			if err != nil || m.Matched {
				t.Fatalf("matched without a bound lookup failure: %+v, %v", m, err)
			}
		})
	}
}

func TestReleaseLookupRequiresJobConsensus(t *testing.T) {
	in := lookupInput("curl -f "+cpodEndpoint, lookupShell)
	unknown := []string{"unrelated error"}
	jobs := []JobEvidence{
		{ID: "1", Conclusion: "failure", Complete: true, EvidenceVersion: EvidenceVersion, Lines: in.Lines, LineSources: in.LineSources},
		{ID: "2", Conclusion: "failure", Complete: true, EvidenceVersion: EvidenceVersion, Lines: unknown, LineSources: contiguousSources(unknown)},
	}

	signal, _, err := New(Registry(), nil).ClassifyJobs(t.Context(), in, jobs, true)
	if err != nil || signal.Authoritative || !signal.ReviewRequired || signal.ClassifierID != "mixed-job-evidence" {
		t.Fatalf("mixed-job assessment=%+v err=%v", signal, err)
	}
}

func TestReleaseLookupPipelinePropagatesFailure(t *testing.T) {
	hegel.Test(t, func(ht *hegel.T) {
		page := hegel.Draw(ht, hegel.Integers(1, 100))
		request := "TAG=$(curl -fsSL 'https://api.github.com/repos/helm/helm/releases?per_page=" + strconv.Itoa(page) + "' | jq -r .tag_name | sort -rV | head -n1)"
		strict := hegel.Draw(ht, hegel.Booleans())
		runnerPipefail := hegel.Draw(ht, hegel.Booleans())

		script := []string{}
		if strict {
			script = append(script, "set -euo pipefail")
		}

		version := strconv.Itoa(hegel.Draw(ht, hegel.Integers(1, 100)))
		script = append(script, "grep -q '^version: "+version+`\.' snapcraft.yaml`, request)

		shell := "shell: /bin/bash -e {0}"
		if runnerPipefail {
			shell = lookupShell
		}

		in := lookupInput(strings.Join(script, "\n"), shell)

		match, err := (githubReleaseLookupClassifier{}).Classify(t.Context(), in)
		if err != nil || match.Matched != (runnerPipefail || strict) {
			ht.Fatalf("strict=%t runner pipefail=%t: %+v, %v", strict, runnerPipefail, match, err)
		}
	})
}

func TestReleaseLookupExplicitExitAgreesWithRunner(t *testing.T) {
	hegel.Test(t, func(ht *hegel.T) {
		status := hegel.Draw(ht, hegel.Integers(0, 256))

		runner := status
		if hegel.Draw(ht, hegel.Booleans()) {
			runner = hegel.Draw(ht, hegel.Integers(1, 255))
		}

		in := lookupInput("TAG=$(curl -f "+cpodEndpoint+" | jq -r .tag_name) || exit "+strconv.Itoa(status), lookupShell)
		in.Lines[len(in.Lines)-1] = "##[error]Process completed with exit code " + strconv.Itoa(runner) + "."
		m, err := (githubReleaseLookupClassifier{}).Classify(t.Context(), in)

		want := status > 0 && status <= 255 && runner == status
		if err != nil || m.Matched != want {
			ht.Fatalf("guard=%d runner=%d: %+v, %v", status, runner, m, err)
		}
	})
}

func TestMultilineReleaseLookupPreservesFailureEvidence(t *testing.T) {
	hegel.Test(t, func(ht *hegel.T) {
		parts := hegel.Draw(ht, hegel.Integers(1, 12))
		request := "API=" + cpodEndpoint + "\nTAG=$(curl -f " + strings.Repeat("\\\n --silent ", parts) + `"$API" | jq -r .tag_name)`
		in := lookupInput(request, lookupShell)
		m, err := (githubReleaseLookupClassifier{}).Classify(t.Context(), in)

		published := m.Evidence[:min(len(m.Evidence), operation.MaxClassificationEvidence)]
		if err != nil || !m.Matched || !slices.Contains(published, releaseForbidden) || !slices.Contains(published, in.Lines[len(in.Lines)-1]) {
			ht.Fatalf("%d continued lines: evidence %v, %v", parts, m.Evidence, err)
		}
	})
}

func TestReleaseStreamRequiresBoundFailure(t *testing.T) {
	hegel.Test(t, func(ht *hegel.T) {
		id := strconv.Itoa(hegel.Draw(ht, hegel.Integers(1, 65535)))
		stream := "curl: (92) HTTP/2 stream " + id + " was not closed cleanly: CANCEL (err 8)"
		in := lookupInput("TAG=$(curl -fsSL "+cpodEndpoint+" | jq -r .tag_name)", lookupShell)
		i := len(in.Lines) - 2
		in.Lines[i] = stream

		message := hegel.Draw(ht, hegel.SampledFrom([]string{"", "jq: parse error: Unfinished string at EOF at line 1, column 10", "jq: unrelated error"}))
		if message != "" {
			in.Lines = slices.Insert(in.Lines, i+1, message)
		}

		in.LineSources = contiguousSources(in.Lines)
		gap := hegel.Draw(ht, hegel.Integers(0, 3))
		in.LineSources[len(in.LineSources)-1].Line += gap
		m, err := (transportClassifier{}).Classify(t.Context(), in)

		want := gap == 0 && message != "jq: unrelated error"
		if err != nil || m.Matched != want || (want && !slices.Contains(m.Evidence, stream)) {
			ht.Fatalf("stream %s followed by %q, gap %d: %+v, %v", id, message, gap, m, err)
		}
	})
}
