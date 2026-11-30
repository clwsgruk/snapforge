package operation

import (
	"net/url"
	"time"
)

// Effect receipt identities shared with the snapshot projection.
const (
	EffectPullRequest = "pull-request"
	EffectComment     = "comment"
	EffectRerun       = "rerun"
	EffectCancel      = "cancel"
	EffectStaging     = "staging"
)

// EffectTargetRun identifies a target repository's immutable workflow attempt.
type EffectTargetRun struct {
	Repository string `json:"repository"`
	ID         int64  `json:"run_id"`
	Attempt    int    `json:"run_attempt"`
}

// EffectReceipt is the verified target result of an apply operation. It is the
// producer-side counterpart of snapshot.Receipt; only the publisher projects it
// into dashboard.json, never the untrusted worker.
type EffectReceipt struct {
	Effect     string           `json:"effect"`
	Repository string           `json:"repository"`
	URL        string           `json:"url,omitempty"`
	Number     int              `json:"number,omitempty"`
	TargetRun  *EffectTargetRun `json:"target_run,omitempty"`
	RecordedAt time.Time        `json:"recorded_at"`
}

func validateEffectReceipt(envelope Envelope, problems *problems) {
	receipt := envelope.Receipt
	if receipt == nil {
		return
	}

	problems.check(envelope.Kind == KindApply, "receipt applies only to apply operations")
	problems.check(validEffect(receipt.Effect), "receipt.effect %q is not recognised", receipt.Effect)
	problems.check(repository.MatchString(receipt.Repository), "receipt.repository must be owner/name")
	problems.check(receipt.Number >= 0, "receipt.number cannot be negative")
	problems.check(!receipt.RecordedAt.IsZero(), "receipt.recorded_at is required")
	validateReceiptLink(problems, receipt.URL)

	if receipt.TargetRun != nil {
		problems.check(repository.MatchString(receipt.TargetRun.Repository) && receipt.TargetRun.Repository == receipt.Repository &&
			receipt.TargetRun.ID > 0 && receipt.TargetRun.Attempt > 0, "receipt.target_run must match its repository and identify a positive attempt")
	}
}

func validEffect(effect string) bool {
	switch effect {
	case EffectPullRequest, EffectComment, EffectRerun, EffectCancel, EffectStaging:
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

	envelope := Envelope{Kind: KindApply, Receipt: &r}
	validateEffectReceipt(envelope, &p)

	return p.err()
}
