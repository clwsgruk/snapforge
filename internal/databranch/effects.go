package databranch

import (
	"regexp"
	"strings"

	"github.com/clwsgruk/snapforge/internal/operation"
)

var effectHeadSHA = regexp.MustCompile(`^[0-9a-f]{40}$`)

// EffectBinding identifies the live target guarded by an apply operation. Run
// effects require the exact run attempt and head; FYI effects require the issue
// or pull request number and kind. The pending action's binding hash covers this
// entire structure and is rechecked before any target credential is used.
type EffectBinding struct {
	WorkflowID        int64                      `json:"workflow_id,omitempty"`
	WorkflowURL       string                     `json:"workflow_url,omitempty"`
	Run               *operation.EffectTargetRun `json:"run,omitempty"`
	HeadSHA           string                     `json:"head_sha,omitempty"`
	TimeoutConclusion string                     `json:"timeout_conclusion,omitempty"` // Exact live conclusion authorized by a confirmed job timeout.
	IssueNumber       int                        `json:"issue_number,omitempty"`
	IssueKind         string                     `json:"issue_kind,omitempty"`
}

func (b *EffectBinding) validate(p *problems, field, repository, kind string) {
	if b == nil {
		return
	}

	p.check(b.WorkflowID >= 0 && (b.WorkflowID != 0) == (b.WorkflowURL != ""), "%s.workflow_id and workflow_url must be bound together", field)

	if b.WorkflowID > 0 {
		p.check(b.Run == nil && b.IssueNumber == 0 && strings.HasPrefix(b.WorkflowURL, "https://github.com/"+repository+"/") &&
			operation.IsDiagnostic(b.WorkflowURL), "%s.workflow_url must identify the bound repository", field)
	}

	if b.TimeoutConclusion != "" {
		p.check(kind == string(operation.ActionRerun) && b.Run != nil && (b.TimeoutConclusion == "cancelled" || b.TimeoutConclusion == "timed_out"),
			"%s.timeout_conclusion requires a bound rerun cancelled or timed out by GitHub", field)
	}

	if b.Run != nil {
		p.check(operation.ValidRepository(b.Run.Repository) && b.Run.Repository == repository && b.Run.ID > 0 && b.Run.Attempt > 0,
			"%s.run must match the pending action repository and identify a positive run attempt", field)
		p.check(effectHeadSHA.MatchString(b.HeadSHA), "%s.head_sha must be a lowercase Git commit SHA", field)
	} else {
		p.check(b.HeadSHA == "", "%s.head_sha requires a target run", field)
	}

	p.check(b.IssueNumber >= 0, "%s.issue_number cannot be negative", field)
	p.check(b.IssueKind == "" || b.IssueKind == "issue" || b.IssueKind == "pull-request",
		"%s.issue_kind must be issue or pull-request", field)
	p.check((b.IssueNumber > 0) == (b.IssueKind != ""), "%s issue number and kind must be present together", field)
}
