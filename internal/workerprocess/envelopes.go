package workerprocess

import (
	"fmt"

	"github.com/clwsgruk/snapforge/internal/operation"
)

// WriteEnvelope atomically writes a canonical envelope and returns the digest of the published bytes.
func WriteEnvelope(path string, envelope operation.Envelope) (string, error) {
	data, err := operation.Encode(envelope)
	if err != nil {
		return "", err
	}

	if err := WriteFile(path, data); err != nil {
		return "", fmt.Errorf("write %s envelope: %w", envelope.EventID, err)
	}

	return operation.PayloadDigest(data), nil
}
