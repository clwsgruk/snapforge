package operation

import (
	"bytes"
	_ "embed"
	"encoding/json"
	"strconv"
	"strings"
	"sync"

	"github.com/go-json-experiment/json/jsontext"
	"github.com/santhosh-tekuri/jsonschema/v6"
)

// ResultContract identifies the purpose-specific result schemas used by the worker.
const ResultContract = "maintenance-agent-result-v2"

//go:embed schemas/classify.json
var classifierSchema string

//go:embed schemas/remediate.json
var repairSchema string

// ResultSchema returns the schema sent to the model for this purpose.
func ResultSchema(purpose AgentPurpose) string {
	switch purpose {
	case "classify":
		return strings.TrimSpace(classifierSchema)
	case "remediate":
		return strings.TrimSpace(repairSchema)
	default:
		return ""
	}
}

var compiledResults = sync.OnceValue(func() map[AgentPurpose]*jsonschema.Schema {
	compiler := jsonschema.NewCompiler()
	result := make(map[AgentPurpose]*jsonschema.Schema)

	for _, purpose := range []AgentPurpose{"classify", "remediate"} {
		schema, err := jsonschema.UnmarshalJSON(strings.NewReader(ResultSchema(purpose)))
		if err != nil {
			panic(err) // Embedded, source-controlled schema.
		}

		name := string(purpose) + ".json"
		if err := compiler.AddResource(name, schema); err != nil {
			panic(err)
		}

		result[purpose] = compiler.MustCompile(name)
	}

	return result
})

// CheckAnswer validates a bounded worker result against the exact prompted schema.
// Only a bounded, independently public-safe canonical copy is returned for display.
func CheckAnswer(purpose AgentPurpose, data, credential []byte) (json.RawMessage, bool) {
	schema := compiledResults()[purpose]
	if schema == nil || len(data) > 1<<20 || !jsontext.Value(data).IsValid() {
		return nil, false
	}

	var value map[string]any
	if json.Unmarshal(data, &value) != nil || schema.Validate(value) != nil {
		return nil, false
	}

	if purpose == "classify" {
		var classification struct{ Confidence json.Number }
		if json.Unmarshal(data, &classification) != nil || !ValidConfidence(classification.Confidence) {
			return nil, false
		}

		value["confidence"] = classification.Confidence
	}

	wire, err := json.Marshal(value)
	if err != nil || len(wire) > maxSessionTextRunes || privateKeyDelimiter.Match(wire) || !safeAnswerValues(value, string(credential)) {
		return nil, true
	}

	return wire, true
}

// ValidConfidence reports whether a JSON number lies in [0, 1] before float64 rounding. Work on
// the mantissa and point position so even a very large exponent stays bounded.
func ValidConfidence(number json.Number) bool {
	raw := jsontext.Value(number)
	if raw.Kind() != jsontext.KindNumber || !raw.IsValid() {
		return false
	}

	mantissa, exponent, _ := strings.Cut(strings.ToLower(string(number)), "e")
	magnitude := strings.TrimPrefix(mantissa, "-")
	whole, fraction, _ := strings.Cut(magnitude, ".")
	digits := whole + fraction

	significant := strings.TrimLeft(digits, "0")
	if significant == "" {
		return true
	}

	if mantissa != magnitude {
		return false
	}

	shift, _ := strconv.ParseInt(exponent, 10, 32) // Empty means zero; overflow saturates outside any bounded mantissa.
	point := int64(len(whole)-(len(digits)-len(significant))) + shift

	return point < 1 || point == 1 && strings.TrimRight(significant, "0") == "1"
}

func safeAnswerValues(value any, credential string) bool {
	switch v := value.(type) {
	case string:
		return SessionText(v) == v && (credential == "" || !strings.Contains(v, credential))
	case []any:
		for _, entry := range v {
			if !safeAnswerValues(entry, credential) {
				return false
			}
		}
	case map[string]any:
		for _, entry := range v {
			if !safeAnswerValues(entry, credential) {
				return false
			}
		}
	}

	return true
}

func (s AgentSession) safeAnswer() bool {
	switch s.ValidatedFor {
	case "":
		return len(s.Answer) == 0 // Legacy or unvalidated invocation.
	case "classify":
		if s.Status != "completed" {
			return false
		}
	case "remediate":
		if s.Status != "completed" && s.Status != "no-change" {
			return false
		}
	default:
		return false
	}

	if len(s.Answer) == 0 {
		return true
	}

	var fields struct{ Status string }
	if json.Unmarshal(s.Answer, &fields) != nil || fields.Status != s.Status {
		return false
	}

	wire, valid := CheckAnswer(s.ValidatedFor, s.Answer, nil)

	return valid && bytes.Equal(wire, s.Answer)
}
