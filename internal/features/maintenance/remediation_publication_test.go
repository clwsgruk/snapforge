package maintenance

import (
	"strings"
	"testing"

	"github.com/clwsgruk/snapforge/internal/features/remediation"
	"github.com/clwsgruk/snapforge/internal/harness"
)

func TestRemediationTitleUsesRepairPurpose(t *testing.T) {
	input := remediationInput{
		Finding:            harness.Finding{Repository: "snapcrafters/webkitgtk-sdk", Summary: "Release workflow failed"},
		RequiredValidators: []string{"github-workflow"},
	}

	result := remediation.Result{PRTitle: "fix(webkitgtk): guard WebDriver logging when disabled"}
	if got := remediationCommitMessage(input, result); got != result.PRTitle {
		t.Fatalf("title=%q want=%q", got, result.PRTitle)
	}

	if got := remediationCommitMessage(input, remediation.Result{}); got != "fix(webkitgtk-sdk): repair GitHub workflow configuration" {
		t.Fatalf("legacy title=%q", got)
	}
}

func TestProposalBody(t *testing.T) {
	input := remediationInput{
		Finding:        harness.Finding{ID: "finding-42", Summary: "SDK release failed", SourceURL: "https://github.com/snapcrafters/sdk/actions/runs/42"},
		Classification: harness.Classification{Summary: "Non-transient compiler failure"},
	}
	proposal := harness.Proposal{
		ID: "proposal-42", ExecutionID: "repair:42", Repository: "snapcrafters/sdk", BaseSHA: "base",
		StagingRepository: "bot/sdk", StagingCommitSHA: "staged", PatchHash: "patch-digest", ValidationHash: "validation-digest",
	}
	summary := "The [upstream update](https://github.com/upstream/sdk/commit/123) introduced an unguarded logging channel.\n\nGuard it when logging is disabled."
	body := proposalBody(input, proposal, summary, " @operator ")

	review, metadata, ok := strings.Cut(body, "<details>\n<summary>Snapforge Metadata</summary>")
	if !ok || !strings.HasSuffix(body, "</details>") {
		t.Fatalf("missing collapsed metadata: %s", body)
	}

	for _, want := range []string{input.Finding.Summary, "[Original failure or issue](" + input.Finding.SourceURL + ")", summary} {
		if !strings.Contains(review, want) {
			t.Errorf("review description missing %q: %s", want, review)
		}
	}

	for _, want := range []string{"finding-42", "proposal-42", "repair:42", "patch-digest", "validation-digest", input.Classification.Summary, "https://github.com/snapcrafters/sdk/commit/base", "https://github.com/bot/sdk/commit/staged", "@operator"} {
		if strings.Contains(review, want) || !strings.Contains(metadata, want) {
			t.Errorf("metadata misplaced or missing %q: %s", want, body)
		}
	}
}

func TestProposalBodyLegacySummary(t *testing.T) {
	input := remediationInput{Finding: harness.Finding{Summary: "Build failed"}, Classification: harness.Classification{Summary: "Compiler failure"}}
	body := proposalBody(input, harness.Proposal{}, " \n ", "")

	review, _, _ := strings.Cut(body, "<details>")
	if !strings.Contains(review, input.Classification.Summary) {
		t.Errorf("missing legacy summary fallback: %s", body)
	}

	for _, unwanted := range []string{"[Original failure", "[Base commit]", "[Staging commit]", "@ this"} {
		if strings.Contains(body, unwanted) {
			t.Errorf("empty optional field generated %q: %s", unwanted, body)
		}
	}
}
