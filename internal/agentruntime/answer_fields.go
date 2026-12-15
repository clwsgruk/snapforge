package agentruntime

import (
	"bytes"
	"encoding/json"
	"slices"

	"github.com/clwsgruk/snapforge/internal/operation"
	"github.com/go-json-experiment/json/jsontext"
)

type answerField struct{ name, jsonType string }

var answerFields = [...]answerField{
	{"status", "string"}, {"summary", "string"}, {"evidence", "array"}, {"disposition", "string"}, {"confidence", "number"},
}

func validateAnswer(text []byte, strict bool, key []byte) (json.RawMessage, operation.ClassificationRejection, int) {
	if diagnostic, code := inspectAnswerTokens(text, strict, key); code != 0 {
		return nil, diagnostic, code
	}

	// Only the prompted schema decides strict acceptance. The checks below
	// diagnose a rejection. A withheld public copy is still a valid answer.
	if strict {
		if _, valid := operation.CheckAnswer("classify", text, key); valid {
			return text, operation.ClassificationRejection{}, 0
		}
	}

	decoder := json.NewDecoder(bytes.NewReader(text))
	decoder.UseNumber()

	var value any
	if err := decoder.Decode(&value); err != nil {
		return nil, operation.ClassificationRejection{Reason: "invalid-json"}, 68
	}

	fields, ok := value.(map[string]any)
	if !ok {
		return nil, operation.ClassificationRejection{Reason: "expected-object", Actual: answerType(value)}, 69
	}

	if !strict {
		if fields["output_contract"] == operation.LegacyResultContract {
			delete(fields, "output_contract")
		}

		if evidence, ok := fields["evidence"].(string); ok {
			fields["evidence"] = []any{evidence}
		}
	}

	if rejection := checkAnswerFields(fields, strict); rejection.Reason != "" {
		return nil, rejection, 69
	}

	if strict {
		return nil, operation.ClassificationRejection{Reason: "invalid-fields"}, 69
	}

	wire, err := json.Marshal(fields)
	if err != nil {
		return nil, operation.ClassificationRejection{Reason: "invalid-json"}, 68
	}

	return wire, operation.ClassificationRejection{}, 0
}

func checkAnswerFields(fields map[string]any, strict bool) operation.ClassificationRejection {
	for name := range fields {
		if !slices.ContainsFunc(answerFields[:], func(field answerField) bool { return field.name == name }) {
			return operation.ClassificationRejection{Reason: "unknown-field"}
		}
	}

	for _, field := range answerFields {
		value, present := fields[field.name]
		if !present && (strict || field.name == "disposition" || field.name == "confidence") {
			return operation.ClassificationRejection{Reason: "missing-field", Field: field.name}
		}

		if actual := answerType(value); present && actual != field.jsonType {
			return operation.ClassificationRejection{Reason: "wrong-type", Field: field.name, Actual: actual}
		}
	}

	evidence, _ := fields["evidence"].([]any)
	for _, item := range evidence {
		if _, ok := item.(string); !ok {
			return operation.ClassificationRejection{Reason: "wrong-type", Field: "evidence-item", Actual: answerType(item)}
		}

		if strict && item == "" {
			return operation.ClassificationRejection{Reason: "invalid-value", Field: "evidence-item"}
		}
	}

	var invalid string

	switch {
	case fields["status"] != nil && fields["status"] != "completed":
		invalid = "status"
	case strict && fields["summary"] == "":
		invalid = "summary"
	case !slices.Contains([]string{"transient", "non-transient", "blocked", "unknown"}, fields["disposition"].(string)):
		invalid = "disposition"
	case !answerConfidence(fields, strict):
		invalid = "confidence"
	default:
		return operation.ClassificationRejection{}
	}

	return operation.ClassificationRejection{Reason: "invalid-value", Field: invalid}
}

func answerConfidence(fields map[string]any, strict bool) bool {
	number := fields["confidence"].(json.Number)
	if strict {
		return operation.ValidConfidence(number)
	}

	// Legacy output normalized fractions/exponents as float64, even when the
	// written decimal was close enough to an endpoint to round onto it.
	if number == "-0" {
		number = "0" // Legacy integer -0 normalized to zero before serialization.
	}

	confidence, _ := number.Float64()
	fields["confidence"] = confidence

	return confidence >= 0 && confidence <= 1
}

func answerType(value any) string {
	switch value.(type) {
	case map[string]any:
		return "object"
	case []any:
		return "array"
	case string:
		return "string"
	case json.Number:
		return "number"
	case bool:
		return "boolean"
	default:
		return "null"
	}
}

// Scan all decoded strings, including object names and shadowed duplicate values,
// before any map can discard or normalize a credential-bearing string.
func inspectAnswerTokens(text []byte, strict bool, key []byte) (operation.ClassificationRejection, int) {
	decoder := jsontext.NewDecoder(bytes.NewReader(text), jsontext.AllowDuplicateNames(true), jsontext.AllowInvalidUTF8(!strict))
	for {
		token, err := decoder.ReadToken()
		if err != nil {
			return answerSyntax(text, decoder), 68
		}

		if token.Kind() == jsontext.KindString && len(key) != 0 && bytes.Contains([]byte(token.String()), key) {
			return operation.ClassificationRejection{Reason: "credential"}, 71
		}

		if decoder.StackDepth() == 0 {
			break
		}
	}

	end := nextAnswerByte(text, int(decoder.InputOffset()))
	if end != len(text) {
		return answerPosition(text, "extra-data", end), 68
	}

	// The token scan established every other syntax and Unicode requirement.
	if !jsontext.Value(text).IsValid(jsontext.AllowInvalidUTF8(!strict)) {
		return operation.ClassificationRejection{Reason: "duplicate-field"}, 69
	}

	return operation.ClassificationRejection{}, 0
}
