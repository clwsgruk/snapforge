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
