package operation

import (
	"crypto/sha256"
	"encoding/hex"
	"strings"
	"time"
)

const (
	// FYICooldown is the minimum age of an issue or pull request before an automatic notice.
	FYICooldown = 24 * time.Hour

	automaticEffectPrefix = "op-auto-apply-"
)

// AutomaticEffectIDs deduplicates reruns by their exact target action and other
// effects by finding. Previously reserved reruns keep their persisted request ID.
func (s Subject) AutomaticEffectIDs(action Action, reservedRequest string) (operationID, requestID string) {
	id, request := automaticIDs(s.Repository, s.FindingID)
	if action == ActionRerun && reservedRequest != request {
		// The scan action ID binds the finding, target run, attempt and head.
		return automaticIDs(s.Repository, s.ActionID)
	}

	return id, request
}

func automaticIDs(repository, key string) (operationID, requestID string) {
	hash := sha256.Sum256([]byte(repository + "\x00" + key))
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
