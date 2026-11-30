package operation

import (
	"crypto/sha256"
	"encoding/hex"
	"encoding/json"
	"fmt"
)

// Digest returns the canonical SHA-256 digest of a batch section. Reconcile
// uses it in ScanBatch.ResultDigest to authorize exactly this staged result;
// formatting differences in the producer's JSON artifact do not affect it.
func (b ScanBatchResult) Digest() (string, error) {
	encoded, err := json.Marshal(b)
	if err != nil {
		return "", fmt.Errorf("encode scan batch digest: %w", err)
	}

	sum := sha256.Sum256(encoded)

	return "sha256:" + hex.EncodeToString(sum[:]), nil
}
