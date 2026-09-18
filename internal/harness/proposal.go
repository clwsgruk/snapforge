package harness

import (
	"crypto/sha256"
	"encoding/hex"
	"encoding/json"
)

// ApprovalBindingHash binds an approval to the exact base, patch, validation and
// staging commit. The ordered JSON encoding is retained for persisted approvals.
func (p Proposal) ApprovalBindingHash() string {
	payload, _ := json.Marshal([]string{p.BaseSHA, p.PatchHash, p.ValidationHash, p.StagingCommitSHA}) // Strings always encode.
	hash := sha256.Sum256(payload)

	return hex.EncodeToString(hash[:])
}
