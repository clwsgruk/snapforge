package operation

import (
	"crypto/sha256"
	"encoding/hex"
	"strings"
)

const automaticRepairPrefix = "op-repair-auto-"

const (
	// AutomaticRepairActor is the bot behind the controller's GITHUB_TOKEN.
	AutomaticRepairActor = "github-actions[bot]"
	// AutomaticRepairActorID is the bot's immutable numeric GitHub identity.
	AutomaticRepairActorID = 41898282
)

// UsesAutomaticRepairNamespace reports whether an operation ID must be bound
// to an automatic repair reservation.
func UsesAutomaticRepairNamespace(id string) bool {
	return strings.HasPrefix(id, automaticRepairPrefix)
}

// AutomaticRepairID identifies one initial repair for a repository finding.
// Operator retries and revisions have their own identities.
func AutomaticRepairID(repository, findingID string) string {
	sum := sha256.Sum256([]byte(repository + "\x00" + findingID))

	return automaticRepairPrefix + hex.EncodeToString(sum[:16])
}
