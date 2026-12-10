package agentruntime

import (
	"bufio"
	"encoding/json"
	"io"
)

// Bound the memory for any one OpenCode JSONL event. Streaming across events
// allows a long tool session to finish with a small final answer.
const maxEventBytes = 64 << 20

func eventScanner(r io.Reader) *bufio.Scanner {
	scanner := bufio.NewScanner(r)
	scanner.Buffer(make([]byte, 4096), maxEventBytes+1) // Room for the line terminator.

	return scanner
}

// Decode only the fields each consumer needs. Field names are case-sensitive
// and an unexpected field type does not invalidate unrelated fields.
type jsonObject map[string]json.RawMessage

func asJSONObject(raw []byte) jsonObject {
	var obj jsonObject
	if json.Unmarshal(raw, &obj) != nil {
		return nil
	}

	return obj
}

func (obj jsonObject) string(field string) string {
	var value string
	if json.Unmarshal(obj[field], &value) != nil {
		return ""
	}

	return value
}
