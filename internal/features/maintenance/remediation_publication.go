package maintenance

import (
	"fmt"
	"slices"
	"strings"

	"github.com/clwsgruk/snapforge/internal/harness"
)

func remediationCommitMessage(input remediationInput) string {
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

func proposalBody(input remediationInput, proposal harness.Proposal, login string) string {
	return fmt.Sprintf("Automated remediation for `%s`.\n\nClassification: %s\n\nPatch: `%s`\nValidation: `%s`\nStaging commit: `%s`\n\n@%s this validated repair is ready for review.",
		input.Finding.ID, input.Classification.Summary, proposal.PatchHash, proposal.ValidationHash, proposal.StagingCommitSHA,
		strings.TrimPrefix(strings.TrimSpace(login), "@"))
}
