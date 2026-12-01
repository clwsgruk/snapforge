package scan

import (
	"context"
	"fmt"
	"time"

	"github.com/clwsgruk/snapforge/internal/operation"
	"github.com/clwsgruk/snapforge/internal/triage"
	"github.com/clwsgruk/snapforge/internal/workerprocess"
)

// BatchJob binds a manifest batch and its per-attempt output artifacts.
type BatchJob struct {
	Manifest     Manifest
	BatchID      string
	Run          operation.Run
	RequestID    string
	Output       string
	DetailOutput string
}

// BatchNormalization specifies optional artifacts and the worker step outcome.
type BatchNormalization struct {
	Input        string
	DetailInput  string
	StepOutcome  operation.StepOutcome
	GitHubOutput string
}

// ReadManifest reads and validates the bounded manifest required by a scan batch.
func ReadManifest(path string) (Manifest, error) {
	data, err := workerprocess.ReadFile(path, MaxManifestBytes)
	if err != nil {
		return Manifest{}, fmt.Errorf("read scan manifest: %w", err)
	}

	return DecodeManifest(data)
}

// Collect writes the raw envelope and detail for the bound inventory batch.
func (j BatchJob) Collect(ctx context.Context, client Gateway, options Options, now func() time.Time, classify bool) error {
	service := New(client)

	result, err := service.CollectBatch(ctx, j.Manifest, j.BatchID, j.Run.Attempt, options, triage.New(triage.Registry(), nil))
	if err != nil {
		return fmt.Errorf("collect scan batch: %w", err)
	}

	prepared, err := BuildBatchEnvelopeWithClassification(result, j.Run, now(), classify)
	if err != nil {
		return err
	}

	prepared.Envelope.RequestID = j.RequestID

	if err := j.writeEnvelope(prepared.Envelope); err != nil {
		return err
	}

	return workerprocess.WriteFile(j.DetailOutput, prepared.Detail)
}

// Normalize checks worker outputs against the manifest and current Actions run.
func (j BatchJob) Normalize(inputs BatchNormalization, now func() time.Time) error {
	envelopeInput := rawBatchArtifact(inputs.Input, operation.MaxEnvelopeBytes)
	detailInput := rawBatchArtifact(inputs.DetailInput, MaxBatchBytes)

	data, detail, err := NormalizeBatchEnvelope(j.Manifest, j.BatchID, j.Run, j.RequestID, envelopeInput, detailInput, inputs.StepOutcome, now())
	if err != nil {
		return err
	}

	if err := j.writeEnvelope(data); err != nil {
		return err
	}

	if err := j.writeNormalizedDetail(detail); err != nil {
		return err
	}

	// The summary is best effort. Publication depends on the envelope and outputs.
	_ = workerprocess.AppendGitHubSummary(fmt.Sprintf("### Scan batch %s\n\nCollection step: %s\n",
		j.BatchID, inputs.StepOutcome))

	return workerprocess.AppendGitHubOutputs(inputs.GitHubOutput, map[string]string{"event-id": data.EventID})
}

func (j BatchJob) writeEnvelope(envelope operation.Envelope) error {
	encoded, err := operation.Encode(envelope)
	if err != nil {
		return err
	}

	return workerprocess.WriteFile(j.Output, encoded)
}

func (j BatchJob) writeNormalizedDetail(detail []byte) error {
	if detail == nil {
		return workerprocess.RemoveFile(j.DetailOutput)
	}

	return workerprocess.WriteFile(j.DetailOutput, detail)
}

func rawBatchArtifact(path string, limit int64) []byte {
	data, err := workerprocess.ReadOptionalFile(path, limit)
	if err != nil {
		return nil // Unreadable raw worker artifacts normalize as missing inputs.
	}

	return data
}
