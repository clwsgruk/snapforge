package operation

import (
	"encoding/json"
	"fmt"
)

// Encode validates and canonically encodes one operation envelope.
func Encode(envelope Envelope) ([]byte, error) {
	if err := envelope.Validate(); err != nil {
		return nil, err
	}

	data, err := json.MarshalIndent(envelope, "", "  ")
	if err != nil {
		return nil, fmt.Errorf("encode operation envelope: %w", err)
	}

	data = append(data, '\n')
	if len(data) > MaxEnvelopeBytes {
		return nil, fmt.Errorf("%w: encoded envelope is too large", ErrInvalid)
	}

	return data, nil
}
