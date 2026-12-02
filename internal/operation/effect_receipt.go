package operation

import (
	"fmt"
	"net/url"
	"strings"
	"time"
)

// Effect receipt identities shared with the snapshot projection.
const (
	EffectPullRequest = "pull-request"
	EffectComment     = "comment"
	EffectRerun       = "rerun"
	EffectCancel      = "cancel"
	EffectStaging     = "staging"
	EffectEnable      = "enable-workflow"
)

// EffectTargetRun identifies a target repository's immutable workflow attempt.
type EffectTargetRun struct {
	Repository string `json:"repository"`
	ID         int64  `json:"run_id"`
	Attempt    int    `json:"run_attempt"`
}

// EffectReceipt records a target result carried by an apply envelope or
// published by the ledger. The ledger also records staging receipts.
type EffectReceipt struct {
	Effect     string           `json:"effect"`
	Repository string           `json:"repository"`
	URL        string           `json:"url,omitempty"`
	Number     int              `json:"number,omitempty"`
	WorkflowID int64            `json:"workflow_id,omitempty"`
	TargetRun  *EffectTargetRun `json:"target_run,omitempty"`
	RecordedAt time.Time        `json:"recorded_at"`
}

func validateEffectReceipt(envelope Envelope, problems *problems) {
	receipt := envelope.Receipt
	if receipt == nil {
		problems.check(envelope.Kind != KindApply || envelope.Intent == nil ||
			(envelope.Outcome != OutcomeCompleted && envelope.Outcome != OutcomeAlreadyApplied),
			"a successful operator apply requires a receipt")

		return
	}

	problems.check(envelope.Kind == KindApply, "receipt applies only to apply operations")
	problems.check(envelope.Outcome == OutcomeCompleted || envelope.Outcome == OutcomeAlreadyApplied, "receipt requires a successful effect")
	problems.check(envelope.Subject.Repository == receipt.Repository, "receipt.repository must match its operation")

	if envelope.Intent != nil {
		problems.check(receipt.Effect == effectForAction(envelope.Intent.Action), "receipt effect does not match the approved action")
	}

	receipt.validate(problems)
}

func (r EffectReceipt) validate(problems *problems) {
	problems.check(ValidEffect(r.Effect), "receipt.effect %q is not recognised", r.Effect)
	problems.check(repository.MatchString(r.Repository), "receipt.repository must be owner/name")
	problems.check(r.Number >= 0, "receipt.number cannot be negative")
	problems.check(!r.RecordedAt.IsZero(), "receipt.recorded_at is required")
	problems.check((r.Effect == EffectEnable) == (r.WorkflowID > 0) && r.WorkflowID >= 0, "workflow_id must identify the enabled workflow")
	validateReceiptLink(problems, r.URL)

	switch r.Effect {
	case EffectEnable:
		problems.check(r.TargetRun == nil && r.Number == 0 && strings.HasPrefix(r.URL, "https://github.com/"+r.Repository+"/"),
			"enabled workflow requires its repository URL")
	case EffectPullRequest:
		problems.check(r.TargetRun == nil && r.Number > 0 && r.URL == fmt.Sprintf("https://github.com/%s/pull/%d", r.Repository, r.Number),
			"pull request receipt requires its exact numbered URL")
	case EffectComment:
		problems.check(r.TargetRun == nil && r.Number > 0 &&
			(r.URL == fmt.Sprintf("https://github.com/%s/issues/%d", r.Repository, r.Number) ||
				r.URL == fmt.Sprintf("https://github.com/%s/pull/%d", r.Repository, r.Number)),
			"comment receipt requires its exact numbered issue or pull request URL")
	case EffectRerun, EffectCancel:
		validRun := r.TargetRun != nil && r.TargetRun.Repository == r.Repository &&
			r.TargetRun.ID > 0 && r.TargetRun.Attempt > 0 && (r.Effect != EffectRerun || r.TargetRun.Attempt == 1)
		problems.check(validRun && r.Number == 0 && r.URL == receiptRunURL(r.TargetRun), "run receipt requires its exact attempt URL")
	}
}

func receiptRunURL(run *EffectTargetRun) string {
	if run == nil {
		return ""
	}

	return fmt.Sprintf("https://github.com/%s/actions/runs/%d/attempts/%d", run.Repository, run.ID, run.Attempt)
}

func effectForAction(action Action) string {
	switch action {
	case ActionEnable:
		return EffectEnable
	case ActionApprove:
		return EffectPullRequest
	case ActionNotify:
		return EffectComment
	case ActionRerun:
		return EffectRerun
	case ActionCancel:
		return EffectCancel
	default:
		return ""
	}
}

// ValidEffect reports whether the worker and ledger recognize the effect kind.
func ValidEffect(effect string) bool {
	switch effect {
	case EffectPullRequest, EffectComment, EffectRerun, EffectCancel, EffectStaging, EffectEnable:
		return true
	default:
		return false
	}
}

func validateReceiptLink(problems *problems, value string) {
	if value == "" {
		return
	}

	parsed, err := url.Parse(value)
	valid := err == nil && parsed.Scheme == "https" && parsed.Host == "github.com" && parsed.User == nil &&
		parsed.RawQuery == "" && parsed.Fragment == "" && !parsed.ForceQuery && IsDiagnostic(value)
	problems.check(valid, "receipt.url must be a credential-free GitHub HTTPS URL without query or fragment")
}

// Validate checks one effect receipt independently of its envelope.
func (r EffectReceipt) Validate() error {
	var p problems

	r.validate(&p)

	return p.err()
}
