package agent

import (
	"bytes"
	"encoding/json"
	"errors"
	"fmt"
	"io"
	"strings"

	"github.com/clwsgruk/snapforge/internal/operation"
)

const (
	// MaintenanceResultContract is the structured output requested from every
	// repair and classification agent.
	MaintenanceResultContract = operation.ResultContract
	// ResultCompleted reports a successful structured agent response.
	ResultCompleted = "completed"
	// ResultNoChange reports that no repository edit was needed.
	ResultNoChange = "no-change"
	// ResultProviderRefusal reports a model or provider safety refusal.
	ResultProviderRefusal = "provider-refusal"
	// ResultProviderUnavailable reports a provider transport or service failure.
	ResultProviderUnavailable = "provider-unavailable"
)

// resultDiagnostic contains only schema-authored text. Provider values and
// unexpected field names must never be interpolated into this public message.
type resultDiagnostic string

func (d resultDiagnostic) Error() string { return string(d) }

const (
	errUnknownResultField resultDiagnostic = "result.json contains an unexpected field"
	errResultJSON         resultDiagnostic = "result.json must contain one JSON object"
	errResultNull         resultDiagnostic = "result.json contains null. Supply the field's documented type or omit an optional field."
	errResultStatus       resultDiagnostic = "result.json has an unsupported status"
	errNoChangeSummary    resultDiagnostic = "a no-change result needs a summary explaining why"
)

var errInvalidAgentUsage = errors.New("invalid agent usage")

// Usage contains the non-price statistics emitted by the OpenCode adapter.
// Provider result.json cannot nominate these values; the runner reads the
// separate bounded usage.json produced from local CLI events.
type Usage struct {
	Model        string `json:"model"`
	InputTokens  int64  `json:"input_tokens"`
	OutputTokens int64  `json:"output_tokens"`
}

func decodeMaintenanceResult(data []byte) (Result, error) {
	data = bytes.TrimSpace(data)
	if len(data) == 0 || data[0] != '{' {
		return Result{}, errResultJSON
	}

	decoder := json.NewDecoder(bytes.NewReader(data))
	decoder.DisallowUnknownFields()

	var result Result
	if err := decoder.Decode(&result); err != nil {
		if field, ok := errors.AsType[*json.UnmarshalTypeError](err); ok {
			return Result{}, resultFieldError(field.Field)
		}

		if strings.HasPrefix(err.Error(), "json: unknown field ") {
			return Result{}, errUnknownResultField
		}

		return Result{}, errResultJSON
	}

	if _, err := decoder.Token(); !errors.Is(err, io.EOF) {
		return Result{}, errResultJSON
	}

	if err := rejectNullFields(data); err != nil {
		return Result{}, err
	}

	switch result.Status {
	case ResultNoChange:
		if strings.TrimSpace(operation.Diagnostic(result.Summary)) == "" {
			return Result{}, errNoChangeSummary
		}
	case "", ResultCompleted, ResultProviderRefusal, ResultProviderUnavailable:
	default:
		return Result{}, errResultStatus
	}

	// Provider JSON cannot nominate paths in either the runner or monitor.
	result.PatchPath, result.LogPath = "", ""

	return result, nil
}

// encoding/json otherwise accepts null for strings, including array elements.
func rejectNullFields(data []byte) error {
	if !bytes.Contains(data, []byte("null")) {
		return nil
	}

	tokens := json.NewDecoder(bytes.NewReader(data))
	for {
		token, err := tokens.Token()
		switch {
		case errors.Is(err, io.EOF):
			return nil
		case err != nil:
			return errResultJSON
		case token == nil:
			return errResultNull
		}
	}
}

// Type errors can contain provider-controlled text. Publish only known schema fields.
func resultFieldError(field string) error {
	switch field {
	case "verification", "evidence", "commits.paths":
		return resultDiagnostic(field + " must be an array of strings")
	case "summary", "status", "pr_title", "issue_summary", "how_to_test", "commits.subject", "commits.body", "disposition", "patch_path", "log_path":
		return resultDiagnostic(field + " must be a string")
	case "commits":
		return resultDiagnostic("commits must be an array of commit objects")
	case "confidence":
		return resultDiagnostic("confidence must be a number")
	default:
		return resultDiagnostic("result.json contains a field with the wrong type")
	}
}

func decodeUsage(data []byte) (Usage, error) {
	decoder := json.NewDecoder(bytes.NewReader(data))
	decoder.DisallowUnknownFields()

	var usage Usage
	if err := decoder.Decode(&usage); err != nil {
		return Usage{}, fmt.Errorf("decode agent usage: %w", err)
	}

	if _, err := decoder.Token(); !errors.Is(err, io.EOF) {
		return Usage{}, fmt.Errorf("%w: must contain one JSON value", errInvalidAgentUsage)
	}

	invalidModel := usage.Model != "" && (strings.TrimSpace(usage.Model) == "" || strings.ContainsAny(usage.Model, "\x00\r\n"))
	if usage.InputTokens < 0 || usage.OutputTokens < 0 || invalidModel {
		return Usage{}, fmt.Errorf("%w: invalid model or negative token count", errInvalidAgentUsage)
	}

	return usage, nil
}
