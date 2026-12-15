// Package agentruntime runs the model adapter inside the agent container.
package agentruntime

import (
	"bytes"
	"encoding/json"
	"io"
	"unicode/utf8"

	"github.com/clwsgruk/snapforge/internal/operation"
	"github.com/go-json-experiment/json/jsontext"
)

const maxAnswerBytes = 64 << 10

// ClassificationAnswer extracts the last assistant message from an OpenCode
// JSONL stream. On success it returns only the private result (v1 normalized,
// v2 verbatim). On failure it returns no result, a fixed diagnostic and the
// container exit status. A transcript read failure returns status 70.
func ClassificationAnswer(events io.Reader, contract string, key []byte) (json.RawMessage, operation.ClassificationRejection, int) {
	if !operation.ValidResultContract(contract) {
		return nil, operation.ClassificationRejection{}, 64
	}

	var final answerMessage

	scanner := eventScanner(events)
	for scanner.Scan() {
		final.observe(scanner.Bytes())
	}

	// An unreadable row could supersede or extend the previous message.
	if scanner.Err() != nil {
		return nil, operation.ClassificationRejection{}, 70
	}

	if final.tooLarge {
		return nil, operation.ClassificationRejection{Reason: "too-large"}, 65
	}

	if len(final.text) == 0 {
		return nil, operation.ClassificationRejection{Reason: "missing-answer"}, 67
	}

	if len(key) != 0 && bytes.Contains(final.text, key) {
		return nil, operation.ClassificationRejection{Reason: "credential"}, 71
	}

	strict := contract == operation.ResultContract
	if final.invalidUnicode && strict {
		return nil, operation.ClassificationRejection{Reason: "invalid-json"}, 68
	}

	return validateAnswer(final.text, strict, key)
}

type answerMessage struct {
	id             string
	text           []byte
	tooLarge       bool
	invalidUnicode bool
}

func (m *answerMessage) observe(line []byte) {
	if !utf8.Valid(line) {
		return
	}

	event := asJSONObject(line)

	kind := event.string("type")
	switch kind {
	case "text", "reasoning", "tool_use", "step_start", "step_finish":
	default:
		return
	}

	part := asJSONObject(event["part"])
	id := part.string("messageID")
	toolFinish := kind == "step_finish" && part.string("reason") == "tool-calls"

	if kind == "step_finish" && !toolFinish && (part["messageID"] == nil || bytes.Equal(part["messageID"], []byte("null"))) {
		return // Usage-only step finishes may follow the final text.
	}

	if id != m.id || kind == "tool_use" || kind == "step_start" || toolFinish {
		*m = answerMessage{id: id}
	}

	if kind != "text" || id == "" || m.tooLarge {
		return
	}

	raw := part["text"]
	text := part.string("text")

	if len(text) > maxAnswerBytes-len(m.text) {
		m.tooLarge, m.text = true, nil

		return
	}

	if text != "" {
		m.text = append(m.text, text...)
		// encoding/json replaces unpaired UTF-16 escapes with U+FFFD. Retain
		// the distinction from a genuine replacement character for strict v2.
		m.invalidUnicode = m.invalidUnicode || !jsontext.Value(raw).IsValid()
	}
}
