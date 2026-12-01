package action

import (
	"encoding/json"
	"fmt"
	"strconv"
	"time"

	"github.com/clwsgruk/snapforge/internal/operation"
	"github.com/clwsgruk/snapforge/internal/workerprocess"
)

// NormalizationInput identifies the expected operator action and its artifact paths.
type NormalizationInput struct {
	Request      OperatorRequest
	Kind         operation.Kind
	Run          operation.Run
	StepOutcome  operation.StepOutcome
	RawPath      string
	EnvelopePath string
	GitHubOutput string
}

// NormalizeWorkerEnvelope prepares an operator action result for publication.
// An unusable decision result becomes a terminal failure record. An
// unusable apply result is left for recovery because a write may have happened.
func NormalizeWorkerEnvelope(input NormalizationInput, now func() time.Time) error {
	raw, err := workerprocess.ReadOptionalFile(input.RawPath, operation.MaxEnvelopeBytes)
	if err != nil {
		raw = nil // Unreadable output follows the same policy as missing output.
	}

	request := input.Request
	intent := operation.NewIntent(request.Action, request.SubjectID, request.ExpectedBinding, request.Guidance)

	envelope, err := operation.Normalize(raw, operation.Expected{
		OperationID: request.OperationID, Kind: input.Kind, Run: input.Run, Subject: request.Subject, Lineage: request.Lineage,
		RequestID: request.RequestID, IntentDigest: intent.Digest(), Intent: &intent,
		StepOutcome: input.StepOutcome, OccurredAt: now().UTC(),
	})
	if err != nil && input.Kind == operation.KindApply {
		return fmt.Errorf("apply result requires reconciliation: %w", err)
	}

	if err := WriteWorkerEnvelope(input.EnvelopePath, envelope); err != nil {
		return err
	}

	return workerprocess.AppendGitHubOutputs(input.GitHubOutput, map[string]string{
		"event-id": envelope.EventID, "outcome": string(envelope.Outcome), "request_id": envelope.RequestID,
		"action": string(request.Action), "producer-attempt": strconv.Itoa(input.Run.Attempt),
	})
}

// WriteWorkerEnvelope validates and writes a public action envelope.
func WriteWorkerEnvelope(path string, envelope operation.Envelope) error {
	if err := envelope.Validate(); err != nil {
		return err
	}

	data, err := json.MarshalIndent(envelope, "", "  ")
	if err != nil {
		return fmt.Errorf("encode operator envelope: %w", err)
	}

	return workerprocess.WriteFile(path, append(data, '\n'))
}

// WriteAutomaticOutput reports admission or outcome outputs, with an envelope
// file only when the action phase emitted an event.
func WriteAutomaticOutput(event operation.Envelope, mode, envelopePath, githubOutput string) error {
	outputs := map[string]string{"event-id": event.EventID, "mode": mode}
	if event.EventID != "" {
		if err := WriteWorkerEnvelope(envelopePath, event); err != nil {
			return err
		}

		if event.Run != nil {
			outputs["run-attempt"] = strconv.Itoa(event.Run.Attempt)
		}
	}

	return workerprocess.AppendGitHubOutputs(githubOutput, outputs)
}
