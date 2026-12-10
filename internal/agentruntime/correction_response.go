package agentruntime

import (
	"bytes"
	"encoding/json"
	"net/http"
	"strconv"
	"strings"
)

func recordCorrectionResponse(enc *json.Encoder, status int, reply jsonObject) error {
	if reply == nil {
		return correctionError(enc, false)
	}

	if _, failed := reply["error"]; failed || status != http.StatusOK {
		if err := correctionError(enc, correctionRefused(asJSONObject(reply["error"]))); err != nil {
			return err
		}

		return correctionUsage(enc, asJSONObject(reply["usage"]))
	}

	var choices []jsonObject
	if json.Unmarshal(reply["choices"], &choices) != nil || len(choices) != 1 {
		return correctionError(enc, false)
	}

	message := asJSONObject(choices[0]["message"])

	finish := choices[0].string("finish_reason")
	if message == nil || finish == "error" {
		return correctionError(enc, false)
	}

	if finish == "content_filter" || correctionTruthy(message["refusal"]) {
		if err := correctionError(enc, true); err != nil {
			return err
		}
	} else if raw := message["content"]; len(raw) > 0 && raw[0] == '"' {
		part := map[string]string{"messageID": "correction", "text": message.string("content")}
		if err := enc.Encode(map[string]any{"type": "text", "part": part}); err != nil {
			return err
		}
	}

	return correctionUsage(enc, asJSONObject(reply["usage"]))
}

func correctionError(enc *json.Encoder, refused bool) error {
	message := "provider unavailable"
	if refused {
		message = "provider refused"
	}

	return enc.Encode(map[string]any{"type": "error", "error": map[string]string{
		"type": "provider.api", "message": message,
	}})
}

func correctionRefused(failure jsonObject) bool {
	if correctionTruthy(asJSONObject(failure["metadata"])["reasons"]) {
		return true
	}

	message := strings.TrimRight(strings.ToLower(strings.TrimSpace(failure.string("message"))), ".")
	switch message {
	case "provider refused", "provider refused the request", "request was refused":
		return true
	}

	for _, code := range []string{message, failure.string("code"), failure.string("type")} {
		switch code {
		case "content_filter", "content_policy_violation", "provider_refusal", "moderation_error":
			return true
		}
	}

	return false
}

func correctionTruthy(raw json.RawMessage) bool {
	var value any
	if json.Unmarshal(raw, &value) != nil {
		return false
	}

	switch v := value.(type) {
	case bool:
		return v
	case float64:
		return v != 0
	case string:
		return v != ""
	case []any:
		return len(v) > 0
	case map[string]any:
		return len(v) > 0
	default:
		return false
	}
}

func correctionUsage(enc *json.Encoder, usage jsonObject) error {
	if usage == nil {
		return nil
	}

	tokens := map[string]int64{}

	for field, name := range map[string]string{"prompt_tokens": "input", "completion_tokens": "output"} {
		value, err := strconv.ParseInt(string(usage[field]), 10, 64)
		if err == nil && value >= 0 && value < 1<<53 {
			tokens[name] = value
		}
	}

	part := map[string]any{"messageID": "correction", "id": "snapforge-correction-usage", "tokens": tokens}

	if raw := usage["cost"]; len(raw) > 0 && !bytes.Equal(raw, []byte("null")) {
		var cost float64
		if json.Unmarshal(raw, &cost) == nil && cost >= 0 && cost < 1<<53 {
			part["cost"] = cost
		}
	}

	return enc.Encode(map[string]any{"type": "step_finish", "part": part})
}
