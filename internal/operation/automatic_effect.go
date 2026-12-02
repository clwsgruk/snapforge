package operation

import (
	"crypto/sha256"
	"encoding/hex"
	"fmt"
	"strings"
	"time"
)

const (
	// FYICooldown is the minimum age of an issue or pull request before an automatic notice.
	FYICooldown = 24 * time.Hour

	// AutomaticEffectWorkflow is the Actions-bot-only target effect workflow.
	AutomaticEffectWorkflow = "auto-apply.yml"
	automaticEffectPrefix   = "op-auto-apply-"
)

// AutomaticEffectBinding is the reservation identity carried by the Actions
// run title. The publisher also binds it to immutable workflow metadata.
type AutomaticEffectBinding struct {
	OperationID  string
	RequestID    string
	Subject      Subject
	Lineage      Lineage
	IntentDigest string
}

// AutomaticEffectIDs gives one stable automatic effect per repository finding.
func AutomaticEffectIDs(repository, finding string) (operationID, requestID string) {
	hash := sha256.Sum256([]byte(repository + "\x00" + finding))
	id := hex.EncodeToString(hash[:16])

	return automaticEffectPrefix + id, "req-auto-" + id
}

// UsesAutomaticEffectNamespace distinguishes scan reservations from decisions.
func UsesAutomaticEffectNamespace(id string) bool {
	return strings.HasPrefix(id, automaticEffectPrefix)
}

// AutomaticEffectAction permits the target effects a monitor can perform.
func AutomaticEffectAction(action Action) bool {
	return action == ActionRerun || action == ActionNotify || action == ActionEnable
}

// Validate checks the deterministic identity and the canonical title fields.
func (b AutomaticEffectBinding) Validate() error {
	id, request := AutomaticEffectIDs(b.Subject.Repository, b.Subject.FindingID)
	if b.OperationID != id || b.RequestID != request || !ValidRepository(b.Subject.Repository) ||
		!ValidIdentifier(b.Subject.FindingID) || !ValidIdentifier(b.Subject.ActionID) || b.Subject.ProposalID != "" ||
		b.Lineage.RetryOf != "" || !ValidIdentifier(b.Lineage.ParentOperationID) ||
		!strings.HasPrefix(b.Lineage.ParentOperationID, "op-scan-") || !ValidIntentDigest(b.IntentDigest) {
		return fmt.Errorf("%w: invalid automatic effect binding", ErrInvalid)
	}

	return nil
}

// RunName encodes the authenticated automatic workflow's binding.
func (b AutomaticEffectBinding) RunName() (string, error) {
	if err := b.Validate(); err != nil {
		return "", err
	}

	return formatRunName(automaticEffectTitle, map[string]string{
		"op": b.OperationID, "repo": b.Subject.Repository, "finding": b.Subject.FindingID,
		"action": b.Subject.ActionID, "request": b.RequestID, "parent": b.Lineage.ParentOperationID,
		"intent": b.IntentDigest,
	})
}

// ParseAutomaticEffectRunName strictly decodes the fixed title grammar.
func ParseAutomaticEffectRunName(value string) (AutomaticEffectBinding, error) {
	title, err := ParseRunName(value, automaticEffectTitle)
	if err != nil {
		return AutomaticEffectBinding{}, err
	}

	binding := AutomaticEffectBinding{
		OperationID: title.OperationID, RequestID: title.RequestID,
		Subject: title.Subject, Lineage: title.Lineage, IntentDigest: title.IntentDigest,
	}

	return binding, binding.Validate()
}
