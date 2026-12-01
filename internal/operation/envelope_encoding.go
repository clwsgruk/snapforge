package operation

import (
	"bytes"
	"encoding/json"
	"fmt"
)

// Encode validates and canonically encodes one operation envelope.
// Coverage batches without a result omit their optional attempt and digest.
func Encode(envelope Envelope) ([]byte, error) {
	if err := envelope.Validate(); err != nil {
		return nil, err
	}

	var (
		data []byte
		err  error
	)
	if envelope.Scan != nil {
		data, err = marshalCoverageEnvelope(envelope)
	} else {
		data, err = json.MarshalIndent(envelope, "", "  ")
	}

	if err != nil {
		return nil, fmt.Errorf("encode operation envelope: %w", err)
	}

	if len(data) > MaxEnvelopeBytes {
		return nil, fmt.Errorf("%w: encoded envelope is too large", ErrInvalid)
	}

	return append(data, '\n'), nil
}

func marshalCoverageEnvelope(envelope Envelope) ([]byte, error) {
	encoded, err := json.Marshal(envelope)
	if err != nil {
		return nil, err
	}

	decoder := json.NewDecoder(bytes.NewReader(encoded))
	decoder.UseNumber()

	var document map[string]any
	if err := decoder.Decode(&document); err != nil {
		return nil, err
	}

	scan, ok := document["scan"].(map[string]any)
	if !ok {
		return nil, fmt.Errorf("%w: coverage JSON has no scan object", ErrInvalid)
	}

	batches, ok := scan["batches"].([]any)
	if !ok || len(batches) != len(envelope.Scan.Batches) {
		return nil, fmt.Errorf("%w: coverage JSON batch shape differs", ErrInvalid)
	}

	for index, raw := range batches {
		batch, ok := raw.(map[string]any)
		if !ok {
			return nil, fmt.Errorf("%w: coverage JSON batch is not an object", ErrInvalid)
		}

		if len(envelope.Scan.Batches[index].ReturnedRepositories) == 0 {
			delete(batch, "run_attempt")
			delete(batch, "result_digest")
		}
	}

	return json.MarshalIndent(document, "", "  ")
}
