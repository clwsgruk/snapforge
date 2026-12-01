package snapshot

import (
	"regexp"

	"github.com/clwsgruk/snapforge/internal/operation"
)

var effectHeadSHA = regexp.MustCompile(`^[0-9a-f]{40}$`)

// EffectBinding identifies the live target guarded by an apply operation. Run
// effects require the exact run attempt and head; FYI effects require the issue
// or pull request number and kind. The pending action's binding hash covers this
// entire structure and is rechecked before any target credential is used.
type EffectBinding struct {
	Run         *operation.EffectTargetRun `json:"run,omitempty"`
	HeadSHA     string                     `json:"head_sha,omitempty"`
	IssueNumber int                        `json:"issue_number,omitempty"`
	IssueKind   string                     `json:"issue_kind,omitempty"`
}

func (b *EffectBinding) validate(p *problems, field, repository string) {
	if b == nil {
		return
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
