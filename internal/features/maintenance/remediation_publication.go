package maintenance

import (
	"fmt"
	"slices"
	"strings"

	"github.com/clwsgruk/snapforge/internal/features/remediation"
	"github.com/clwsgruk/snapforge/internal/harness"
)

func remediationCommitMessage(input remediationInput, result remediation.Result) string {
	if result.PRTitle != "" {
		return result.PRTitle
	}

	if len(result.Commits) > 0 {
		return result.Commits[0].Subject
	}

	_, scope, _ := strings.Cut(input.Finding.Repository, "/")
	summary := "repair snap build"

	switch {
	case slices.Contains(input.RequiredValidators, "desktop-entry"):
		summary = "repair packaged desktop entries"
	case slices.Contains(input.RequiredValidators, "snapcraft-architecture"):
		summary = "correct build architecture configuration"
	case slices.Contains(input.RequiredValidators, "github-workflow"):
		summary = "repair GitHub workflow configuration"
	}

	return fmt.Sprintf("fix(%s): %s", scope, summary)
}

func proposalBody(input remediationInput, proposal harness.Proposal, summary, login string) string {
	var body strings.Builder
	fmt.Fprintln(&body, input.Finding.Summary)

	if input.Finding.SourceURL != "" {
		fmt.Fprintf(&body, "\n[Original failure or issue](%s)\n", input.Finding.SourceURL)
	}

	if strings.TrimSpace(summary) == "" {
		// Older agents may not have produced a reviewer-facing repair summary.
		summary = input.Classification.Summary
	}

	fmt.Fprintf(&body, "\n%s\n\n<details>\n<summary>Snapforge Metadata</summary>\n\n", strings.TrimSpace(summary))
	fmt.Fprintf(&body, "- Finding: `%s`\n- Proposal: `%s`\n- Execution: `%s`\n- Classification: %s\n", input.Finding.ID, proposal.ID, proposal.ExecutionID, input.Classification.Summary)
	fmt.Fprintf(&body, "- Patch SHA-256: `%s`\n- Validation SHA-256: `%s`\n", proposal.PatchHash, proposal.ValidationHash)

	if proposal.BaseSHA != "" {
		fmt.Fprintf(&body, "- [Base commit](https://github.com/%s/commit/%s)\n", proposal.Repository, proposal.BaseSHA)
	}

	if proposal.StagingRepository != "" && proposal.StagingCommitSHA != "" {
		fmt.Fprintf(&body, "- [Staging commit](https://github.com/%s/commit/%s)\n", proposal.StagingRepository, proposal.StagingCommitSHA)
	}

	if login = strings.TrimPrefix(strings.TrimSpace(login), "@"); login != "" {
		fmt.Fprintf(&body, "\n@%s this validated repair is ready for review.\n", login)
	}

	body.WriteString("\n</details>")

	return body.String()
}
