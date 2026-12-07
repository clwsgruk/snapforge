package operation

import (
	"crypto/sha256"
	"encoding/base64"
	"encoding/hex"
	"fmt"
	"regexp"
	"strings"
)

// Intent binds the operator's verb and expected inputs to a request. Guidance
// is included only as a digest in durable records.
type Intent struct {
	Action          Action `json:"action"`
	SubjectID       string `json:"subject_id"`
	ExpectedBinding string `json:"expected_binding,omitempty"`
	GuidanceDigest  string `json:"guidance_digest,omitempty"`
}

var intentDigestPattern = regexp.MustCompile(`^[A-Za-z0-9_-]{43}$`)

// NewIntent returns the operator action binding without storing guidance.
func NewIntent(action Action, subjectID, binding, guidance string) Intent {
	intent := Intent{Action: action, SubjectID: subjectID, ExpectedBinding: binding}

	if guidance != "" {
		hash := sha256.Sum256([]byte(guidance))
		intent.GuidanceDigest = "sha256:" + hex.EncodeToString(hash[:])
	}

	return intent
}

// Digest is the canonical run-title binding for an operator intent.
func (i Intent) Digest() string {
	hash := sha256.Sum256([]byte(strings.Join([]string{string(i.Action), i.SubjectID, i.ExpectedBinding, i.GuidanceDigest}, "\x00")))

	return base64.RawURLEncoding.EncodeToString(hash[:])
}

// ValidIntentDigest reports whether a title field encodes an intent digest.
func ValidIntentDigest(value string) bool { return intentDigestPattern.MatchString(value) }

// Validate checks the input contract and legal verb for this operation kind.
func (i Intent) Validate(kind Kind) error {
	if !DecisionAction(i.Action) || !ValidIdentifier(i.SubjectID) ||
		(i.ExpectedBinding == "" && !i.Action.RepairReview()) ||
		(i.Action == ActionDismiss && i.ExpectedBinding != "") ||
		(i.ExpectedBinding != "" && !ValidIdentifier(i.ExpectedBinding)) ||
		(i.Action == ActionRevise && !digest.MatchString(i.GuidanceDigest)) ||
		(i.Action != ActionRevise && i.GuidanceDigest != "") ||
		(kind != KindDecision && (kind != KindApply || !ApplyAction(i.Action))) {
		return fmt.Errorf("%w: invalid operator intent", ErrInvalid)
	}

	return nil
}

// Authorizes reports whether outcome was the positive decision for this verb.
func (i Intent) Authorizes(outcome Outcome) bool {
	switch outcome {
	case OutcomeApproved:
		return ApplyAction(i.Action)
	case OutcomeRejected:
		return i.Action == ActionReject
	case OutcomeRevisionRequested:
		return i.Action == ActionRevise
	case OutcomeDismissed:
		return i.Action == ActionDismiss
	case OutcomeRetryRequested:
		return i.Action == ActionRetry
	default:
		return false
	}
}
