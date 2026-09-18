package github

import (
	"bytes"
	"encoding/json"
)

// decodeJSONResponse projects a complete response already validated by go-gh.
func decodeJSONResponse(response json.RawMessage, target any) error {
	decoder := json.NewDecoder(bytes.NewReader(response))
	decoder.UseNumber()

	// go-gh decodes into the interface envelope, allowing nil, typed-nil and
	// nonpointer targets to discard valid responses. Preserve that contract.
	return decoder.Decode(&target)
}
