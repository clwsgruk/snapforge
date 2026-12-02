package agent

import (
	"bytes"
	"encoding/json"
	"errors"
	"fmt"
	"io"
	"strings"
)

const (
	// MaintenanceResultContract is the structured output requested from every
	// repair and classification agent.
	MaintenanceResultContract = "maintenance-agent-result-v1"
	// ResultCompleted reports a successful structured agent response.
	ResultCompleted = "completed"
	// ResultNoChange reports that no repository edit was needed.
	ResultNoChange = "no-change"
	// ResultProviderRefusal reports a model or provider safety refusal.
	ResultProviderRefusal = "provider-refusal"
	// ResultProviderUnavailable reports a provider transport or service failure.
	ResultProviderUnavailable = "provider-unavailable"
)

var (
	errInvalidMaintenanceResult = errors.New("invalid maintenance-agent-result-v1 output")
	errInvalidAgentUsage        = errors.New("invalid agent usage")
)

// Usage contains the non-price statistics emitted by the OpenCode adapter.
// Provider result.json cannot nominate these values; the runner reads the
// separate bounded usage.json produced from local CLI events.
type Usage struct {
	Model        string `json:"model"`
	InputTokens  int64  `json:"input_tokens"`
	OutputTokens int64  `json:"output_tokens"`
}

func decodeMaintenanceResult(data []byte) (Result, error) {
	decoder := json.NewDecoder(bytes.NewReader(data))
	decoder.DisallowUnknownFields()

	var result Result
	if err := decoder.Decode(&result); err != nil {
		return Result{}, fmt.Errorf("%w: %w", errInvalidMaintenanceResult, err)
	}

	if _, err := decoder.Token(); !errors.Is(err, io.EOF) {
		return Result{}, fmt.Errorf("%w: trailing JSON", errInvalidMaintenanceResult)
	}

	switch result.Status {
	case "", ResultCompleted, ResultNoChange, ResultProviderRefusal, ResultProviderUnavailable:
	default:
		return Result{}, fmt.Errorf("%w: unrecognised status %q", errInvalidMaintenanceResult, result.Status)
	}

	// Provider JSON cannot nominate paths in either the runner or monitor.
	result.PatchPath, result.LogPath = "", ""

	return result, nil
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
