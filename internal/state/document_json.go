package state

import (
	"bytes"
	"encoding/json"
)

// decodeDocumentJSON preserves number lexemes in dynamic document fields.
func decodeDocumentJSON(data []byte, target any) error {
	// Validate the whole input before projecting it. Decoder.Decode alone accepts
	// trailing values and can modify target before finding malformed input.
	// Unmarshal also retains the document readers' existing syntax errors.
	var validated json.RawMessage
	if err := json.Unmarshal(data, &validated); err != nil {
		return err
	}

	decoder := json.NewDecoder(bytes.NewReader(data))
	decoder.UseNumber()

	return decoder.Decode(target)
}
