package operation

import (
	"crypto/sha256"
	"encoding/hex"
	"fmt"
	"strings"
)

const (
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

// AutomaticEffectAction permits only guarded reruns and FYI comments.
func AutomaticEffectAction(action Action) bool {
	return action == ActionRerun || action == ActionNotify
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

	return fmt.Sprintf("snapforge:auto-apply:op=%s;repo=%s;finding=%s;action=%s;request=%s;parent=%s;intent=%s",
		b.OperationID, b.Subject.Repository, b.Subject.FindingID, b.Subject.ActionID, b.RequestID,
		b.Lineage.ParentOperationID, b.IntentDigest), nil
}

// ParseAutomaticEffectRunName strictly decodes the fixed title grammar.
func ParseAutomaticEffectRunName(value string) (AutomaticEffectBinding, error) {
	payload, ok := strings.CutPrefix(value, "snapforge:auto-apply:")
	fields := strings.Split(payload, ";")

	keys := []string{"op", "repo", "finding", "action", "request", "parent", "intent"}
	if !ok || len(fields) != len(keys) {
		return AutomaticEffectBinding{}, fmt.Errorf("%w: invalid automatic effect run name", ErrInvalid)
	}

	for index, key := range keys {
		field, ok := strings.CutPrefix(fields[index], key+"=")
		if !ok {
			return AutomaticEffectBinding{}, fmt.Errorf("%w: unexpected automatic effect run name field", ErrInvalid)
		}

		fields[index] = field
	}

	binding := AutomaticEffectBinding{
		OperationID: fields[0], RequestID: fields[4],
		Subject: Subject{Repository: fields[1], FindingID: fields[2], ActionID: fields[3]},
		Lineage: Lineage{ParentOperationID: fields[5]}, IntentDigest: fields[6],
	}

	return binding, binding.Validate()
}
