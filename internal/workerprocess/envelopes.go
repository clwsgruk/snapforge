package workerprocess

import (
	"fmt"

	"github.com/clwsgruk/snapforge/internal/operation"
)

// WriteEnvelope encodes a public operation envelope and atomically writes its artifact.
func WriteEnvelope(path string, envelope operation.Envelope) error {
	data, err := operation.Encode(envelope)
	if err != nil {
		return err
	}

	if err := WriteFile(path, data); err != nil {
		return fmt.Errorf("write %s envelope: %w", envelope.EventID, err)
	}

	return nil
}
