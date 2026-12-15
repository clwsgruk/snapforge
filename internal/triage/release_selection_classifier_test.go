package triage

import (
	"encoding/json"
	"math"
	"os"
	"slices"
	"strconv"
	"strings"
	"testing"

	"github.com/clwsgruk/snapforge/internal/observation"
	"github.com/clwsgruk/snapforge/internal/operation"
	"hegel.dev/go/hegel"
)

func selectionInput(t *testing.T, repo string) Input {
	t.Helper()

	data, err := os.ReadFile("../../fixtures/triage/github-release-selection-" + repo + ".json")
	if err != nil {
		t.Fatal(err)
	}

	var fixture struct{ Jobs []struct{ Log string } }
	if err := json.Unmarshal(data, &fixture); err != nil {
		t.Fatal(err)
	}

	lines := strings.Split(fixture.Jobs[0].Log, "\n")
	for i, line := range lines {
		lines[i] = operation.Diagnostic(line)
	}

	first := slices.IndexFunc(lines, func(line string) bool { return strings.Contains(line, "##[group]Run ") })
	last := slices.IndexFunc(lines, func(line string) bool { return strings.Contains(line, "##[end-action ") })
	lines = lines[first : last+1]

	return Input{
		Finding: observation.Finding{Repository: "snapcrafters/" + repo}, WorkflowPath: updateWorkflow,
		RunAttempt: 1, JobConclusion: "failure", Lines: lines, LineSources: contiguousSources(lines), EvidenceVersion: EvidenceVersion,
	}
}

func TestReleaseSelectionOnlyRetriesFirstAttempt(t *testing.T) {
	for _, repo := range []string{"jenkins", "opentyrian"} {
		input := selectionInput(t, repo)
		hegel.Test(t, func(ht *hegel.T) {
			in := input
			in.RunAttempt = hegel.Draw(ht, hegel.OneOf(hegel.Just(1), hegel.Integers(math.MinInt, math.MaxInt)))

			signal, _, err := New(Registry(), nil).classifySingleJob(t.Context(), in)
			if err != nil || (in.RunAttempt == 1) != signal.Authoritative || (in.RunAttempt != 1) != signal.ReviewRequired {
				ht.Fatalf("attempt %d: %+v, %v", in.RunAttempt, signal, err)
			}
		})
	}
}

func TestReleaseSelectionRequiresOneFailedStep(t *testing.T) {
	for _, repo := range []string{"jenkins", "opentyrian"} {
		input := selectionInput(t, repo)
		hegel.Test(t, func(ht *hegel.T) {
			code := hegel.Draw(ht, hegel.Integers(1, 255))
			other := []string{"##[group]Run other step", "##[endgroup]", "##[error]Process completed with exit code " + strconv.Itoa(code) + "."}
			in := input

			in.Lines = slices.Concat(other, input.Lines)
			if hegel.Draw(ht, hegel.Booleans()) {
				in.Lines = slices.Concat(input.Lines, other)
			}

			in.LineSources = contiguousSources(in.Lines)

			match, err := (releaseSelectionClassifier{}).Classify(t.Context(), in)
			if err != nil || match.Matched {
				ht.Fatalf("second failed shell step: %+v, %v", match, err)
			}
		})
	}
}

func TestReleaseSelectionRequiresBoundReadOnlyScript(t *testing.T) {
	for _, tc := range []struct{ old, replacement string }{
		{"curl -s", "curl --data sample -s"},
		{"api.github.com/repos/", "example.org/repos/"},
		{"/releases ", "/releases/latest "},
		{"grep tag_name", "grep nothing"},
		{"sed -i", "false\nsed -i"},
		{"bash --noprofile --norc -e -o pipefail", "bash -e"},
		{"conclusion=failure", "conclusion=success"},
		{"##[endgroup]", "##[endgroup]\nPermission denied"},
	} {
		in := selectionInput(t, "opentyrian")
		in.Lines = strings.Split(strings.ReplaceAll(strings.Join(in.Lines, "\n"), tc.old, tc.replacement), "\n")
		in.LineSources = contiguousSources(in.Lines)

		match, err := (releaseSelectionClassifier{}).Classify(t.Context(), in)
		if err != nil || match.Matched {
			t.Errorf("replacing %q with %q: %+v, %v", tc.old, tc.replacement, match, err)
		}
	}
}

func TestReleaseSelectionRejectsCompetingDiagnosis(t *testing.T) {
	in := selectionInput(t, "opentyrian")
	in.Annotations = []string{"This request has been automatically failed because it uses a deprecated version of actions/upload-artifact: v3."}

	signal, _, err := New(Registry(), nil).classifySingleJob(t.Context(), in)
	if err != nil || signal.Authoritative || !signal.ReviewRequired {
		t.Fatalf("competing workflow failure: %+v, %v", signal, err)
	}
}

func TestReleaseSelectionUsesPublicReleaseListsAcrossRepositories(t *testing.T) {
	for _, repo := range []string{"jenkins", "opentyrian"} {
		input := selectionInput(t, repo)
		hegel.Test(t, func(ht *hegel.T) {
			owner := hegel.Draw(ht, hegel.FromRegex(`[a-z][a-z0-9-]{0,38}`, true))
			project := hegel.Draw(ht, hegel.FromRegex(`[a-z][a-z0-9._-]{0,48}`, true))
			apiHost := hegel.Draw(ht, hegel.SampledFrom([]string{"api.github.com", "github.com", "api.example.com"}))
			endpoint := "https://" + apiHost + "/repos/" + owner + "/" + project + "/releases"

			original := "https://api.github.com/repos/opentyrian/opentyrian/releases"
			if repo == "jenkins" {
				original = "https://api.github.com/repos/jenkinsci/jenkins/releases"
			}

			in := input
			in.Lines = strings.Split(strings.ReplaceAll(strings.Join(in.Lines, "\n"), original, endpoint), "\n")

			match, err := (releaseSelectionClassifier{}).Classify(t.Context(), in)
			if err != nil || match.Matched != (apiHost == "api.github.com") {
				ht.Fatalf("release list %s: %+v, %v", endpoint, match, err)
			}
		})
	}
}

func TestReleaseSelectionRequiresContinuousFailedOperation(t *testing.T) {
	for _, repo := range []string{"jenkins", "opentyrian"} {
		input := selectionInput(t, repo)
		hegel.Test(t, func(ht *hegel.T) {
			cut := hegel.Draw(ht, hegel.Integers(1, len(input.Lines)-1))
			separateGroup := hegel.Draw(ht, hegel.Booleans())
			in := input

			in.LineSources = slices.Clone(input.LineSources)
			for i := cut; i < len(in.LineSources); i++ {
				if separateGroup {
					in.LineSources[i].Segment++
				} else {
					in.LineSources[i].Line++
				}
			}

			match, err := (releaseSelectionClassifier{}).Classify(t.Context(), in)
			if err != nil || match.Matched {
				ht.Fatalf("interrupted operation at %d: %+v, %v", cut, match, err)
			}
		})
	}
}

func TestReleaseSelectionRequiresEligibleJob(t *testing.T) {
	for _, tc := range []struct {
		name   string
		change func(*Input)
	}{
		{"other workflow", func(in *Input) { in.WorkflowPath = ".github/workflows/release.yml" }},
		{"cancelled job", func(in *Input) { in.JobConclusion = "cancelled" }},
		{"denied request", func(in *Input) { in.Annotations = []string{"Resource not accessible by integration"} }},
	} {
		t.Run(tc.name, func(t *testing.T) {
			in := selectionInput(t, "jenkins")
			tc.change(&in)

			match, err := (releaseSelectionClassifier{}).Classify(t.Context(), in)
			if err != nil || match.Matched {
				t.Fatalf("ineligible job: %+v, %v", match, err)
			}
		})
	}
}
