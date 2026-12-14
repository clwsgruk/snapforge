package action

import (
	"cmp"
	"fmt"
	"regexp"
	"strings"

	"github.com/clwsgruk/snapforge/internal/databranch"
	"github.com/clwsgruk/snapforge/internal/operation"
)

const defaultTestPlan = "From a clean checkout of this PR on amd64, run `snapcraft pack --use-lxd`. " +
	"Check that the build produces a `.snap` file and that the previously failing step passes on this branch."

func pullRequestBody(action databranch.PendingAction, dashboard databranch.Dashboard) string {
	review := action.Review
	issue, link := pullRequestIssue(action, dashboard)

	// Older approvals carry the PR title but lack reviewer text.
	fix := cmp.Or(review.RepairSummary, action.Summary)
	test := cmp.Or(reviewerText(review.HowToTest), defaultTestPlan)

	var body strings.Builder
	fmt.Fprintf(&body, "## Issue\n\n%s\n\n", reviewerText(issue))

	if link != "" {
		label := "Original report"
		if strings.Contains(link, "/actions/runs/") {
			label = "Failed workflow"
		}

		fmt.Fprintf(&body, "[%s](%s)\n\n", label, link)
	}

	fmt.Fprintf(&body, "## Fix\n\n%s\n\n## How to test\n\n%s\n\n", reviewerText(fix), test)
	body.WriteString("@snapcrafters/reviewers please review this change.\n\n")
	body.WriteString("<details>\n<summary>Snapforge details</summary>\n\n")
	fmt.Fprintf(&body, "- Finding `%s`\n- Proposal `%s`\n", action.FindingID, action.ProposalID)
	fmt.Fprintf(&body, "- [Base commit](https://github.com/%s/commit/%s)\n", action.Repository, review.BaseSHA)
	fmt.Fprintf(&body, "- [Staging commit](https://github.com/%s/commit/%s)\n", review.StagingRepository, review.StagingCommitSHA)
	body.WriteString("\n</details>")

	return body.String()
}

var reportPath = regexp.MustCompile(`^(actions/runs/[1-9][0-9]*(/attempts/[1-9][0-9]*)?|(issues|pull)/[1-9][0-9]*)$`)

func pullRequestIssue(action databranch.PendingAction, dashboard databranch.Dashboard) (string, string) {
	var source string

	summary := action.Review.IssueSummary
	for _, finding := range dashboard.Findings {
		if finding.ID == action.FindingID && finding.Repository == action.Repository {
			source = finding.SourceURL
			summary = cmp.Or(summary, finding.Summary)

			break
		}
	}

	// Older approvals can lack a source link or a finding summary.
	classification := databranch.LatestClassification(dashboard.Classifications, action.Repository, action.FindingID)

	var classifiedSource string
	if classification != nil {
		classifiedSource = classification.SourceURL
		summary = cmp.Or(summary, classification.Summary)
	}

	for _, link := range []string{action.Review.FailureURL, source, classifiedSource} {
		path, ok := strings.CutPrefix(link, "https://github.com/"+action.Repository+"/")
		if ok && reportPath.MatchString(path) {
			return summary, link
		}
	}

	return summary, ""
}

// Keep prose and bare upstream URLs readable without allowing HTML, images,
// reference definitions, fences or extra mentions to change the template.
var reviewerEscapes = strings.NewReplacer(
	"&", "&amp;", "<", "&lt;", ">", "&gt;", "@", "&#64;", "#", "&#35;",
	"[", "&#91;", "```", "&#96;&#96;&#96;", "~~~", "&#126;&#126;&#126;",
)

func reviewerText(text string) string {
	text = strings.ReplaceAll(operation.Diagnostic(text), "@snapcrafters/reviewers", "the review team")

	return reviewerEscapes.Replace(text)
}
