package action

import (
	"context"
	"fmt"
	"slices"
	"strings"
	"testing"
	"time"

	"github.com/clwsgruk/snapforge/internal/databranch"
	"github.com/clwsgruk/snapforge/internal/github"
	"github.com/clwsgruk/snapforge/internal/operation"

	"hegel.dev/go/hegel"
)

func TestApprovedRepairDescribesTheChangeBeforeMetadata(t *testing.T) {
	dashboard, request := pullRequestFixture()
	action := dashboard.PendingActions[0]
	review := action.Review
	review.FailureURL = "https://github.com/snapcrafters/example/actions/runs/42/attempts/2"
	review.IssueSummary = "Upstream already applied the patch in https://gitlab.com/example/app/-/commit/ae884c1."
	review.RepairSummary = "Remove the obsolete patch.\n\nKeep the screensaver fix."
	review.HowToTest = "Pull the part and check that the remaining patch applies cleanly."
	spy := pullRequestCreationSpy(review)
	target := ClaimTarget{GitHub: &fakeTarget{}, PullRequestCLI: github.RepositoryCLI{AuthToken: "test", Run: spy.run}}
	refresh := func(context.Context) (databranch.Dashboard, error) { return dashboard, nil }

	event, err := ExecuteClaim(t.Context(), dashboard, request.OperationID, request.Run, target, refresh, func() time.Time { return request.OccurredAt })
	if err != nil || event.Outcome != operation.OutcomeCompleted || len(spy.calls) != len(spy.responses) {
		t.Fatalf("submission %s, err %v", event.Outcome, err)
	}

	arguments := spy.calls[len(spy.calls)-1].arguments
	body := strings.TrimPrefix(arguments[len(arguments)-1], "body=")
	visible, metadata, ok := strings.Cut(body, "<details>")

	want := "## Issue\n\n" + review.IssueSummary + "\n\n[Failed workflow](" + review.FailureURL + ")\n\n" +
		"## Fix\n\n" + review.RepairSummary + "\n\n## How to test\n\n" + review.HowToTest + "\n\n" +
		"@snapcrafters/reviewers please review this change.\n\n"
	if !slices.Contains(arguments, "title="+action.Summary) || !ok || visible != want || !strings.HasSuffix(metadata, "</details>") {
		t.Fatalf("submitted PR = %+v", arguments)
	}

	for _, part := range []string{
		"<summary>Snapforge details</summary>", action.FindingID, action.ProposalID,
		action.Repository + "/commit/" + review.BaseSHA, review.StagingRepository + "/commit/" + review.StagingCommitSHA,
	} {
		if !strings.Contains(metadata, part) {
			t.Errorf("missing %q in %s", part, metadata)
		}
	}
}

func TestOlderApprovalUsesFindingAndBuildInstructions(t *testing.T) {
	dashboard, _ := pullRequestFixture()
	action := dashboard.PendingActions[0]
	dashboard.Findings[0].SourceURL = "https://github.com/snapcrafters/example/issues/3"

	body := pullRequestBody(action, dashboard)
	for _, part := range []string{
		"## Issue\n\nA source defect", "[Original report](https://github.com/snapcrafters/example/issues/3)",
		"## Fix\n\n" + action.Summary, "## How to test", "snapcraft pack --use-lxd", "@snapcrafters/reviewers",
	} {
		if !strings.Contains(body, part) {
			t.Errorf("missing %q in %s", part, body)
		}
	}
}

func TestPullRequestPreservesExactReportLink(t *testing.T) {
	hegel.Test(t, func(ht *hegel.T) {
		dashboard, _ := pullRequestFixture()
		action := dashboard.PendingActions[0]
		number := hegel.Draw(ht, hegel.Integers(1, 99999999))
		route := hegel.Draw(ht, hegel.SampledFrom([]string{"issues", "pull", "actions/runs"}))
		link := fmt.Sprintf("https://github.com/%s/%s/%d", action.Repository, route, number)
		dashboard.Findings[0].SourceURL = link
		suffix := hegel.Draw(ht, hegel.SampledFrom([]string{"/", "#private", "?secret=hide", ")/[wrong](", "/../"}))
		action.Review.FailureURL = link + suffix
		action.Review.RepairSummary = "See " + link + "0 for the related change."

		body := pullRequestBody(action, dashboard)
		if !strings.Contains(body, "]("+link+")") || strings.Contains(body, link+suffix) {
			ht.Fatalf("lost exact link %q or included a malformed link: %s", link, body)
		}
	}, hegel.WithTestCases(1000))
}

func TestPullRequestKeepsReviewerTextInsideTemplate(t *testing.T) {
	hegel.Test(t, func(ht *hegel.T) {
		dashboard, _ := pullRequestFixture()
		action := dashboard.PendingActions[0]
		text := hegel.Draw(ht, hegel.Text().MaxSize(120))
		action.Review.IssueSummary = "## How to test\n\n@snapcrafters/reviewers\n</details>" + text
		action.Review.HowToTest = "[check]: https://example.org/"
		action.Review.RepairSummary = "<details>\n@someone\n```\n~~~\n" + text

		body := pullRequestBody(action, dashboard)
		if strings.Count(body, "@") != 1 || strings.Count(body, "<details>") != 1 || strings.Count(body, "</details>") != 1 ||
			strings.Count(body, "## How to test") != 1 || strings.Contains(body, "[check]:") ||
			!strings.Contains(body, "@snapcrafters/reviewers please review this change.\n\n<details>") {
			ht.Fatalf("review text escaped the template: %s", body)
		}
	}, hegel.WithTestCases(1000))
}
