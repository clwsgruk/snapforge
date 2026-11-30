package collection

import (
	"bytes"
	"strings"
	"testing"
	"time"
	"unicode/utf8"

	"hegel.dev/go/hegel"

	"github.com/clwsgruk/snapforge/internal/features/triage"
	"github.com/clwsgruk/snapforge/internal/operation"
)

func assessedEnvelopeInput(t *testing.T) (Manifest, BatchResult) {
	t.Helper()

	manifest, err := NewManifest(DiscoverRequest{ScanID: "scan-100", FetchedAt: time.Now()},
		DefaultTokenatorRepository, DefaultTokenatorPath, []byte("org: snapcrafters\nrepos:\n  - name: example\n"))
	if err != nil {
		t.Fatalf("build envelope manifest: %v", err)
	}

	service := New(assessedBatchGateway{}, nil)
	service.now = func() time.Time { return time.Date(2026, 11, 30, 12, 0, 0, 0, time.UTC) }

	result, err := service.CollectBatch(t.Context(), manifest, "batch-0001", 1, Options{}, triage.New(triage.Registry(), nil))
	if err != nil {
		t.Fatalf("collect envelope batch: %v", err)
	}

	return manifest, result
}

func envelopeTestRun() operation.Run {
	return operation.Run{Repository: "clwsgruk/snapforge", Workflow: "monitor.yml", ID: 100, Attempt: 1, JobID: 500}
}

func TestBatchEnvelopeAndDetailNormalizeRoundTrip(t *testing.T) {
	manifest, result := assessedEnvelopeInput(t)
	run := envelopeTestRun()
	occurredAt := time.Date(2026, 11, 30, 12, 1, 0, 0, time.UTC)

	prepared, err := BuildBatchEnvelope(result, run, occurredAt)
	if err != nil {
		t.Fatalf("build batch envelope: %v", err)
	}

	envelopeData, err := EncodeEnvelope(prepared.Envelope)
	if err != nil {
		t.Fatalf("encode batch envelope: %v", err)
	}

	if _, err := operation.Decode(envelopeData); err != nil {
		t.Fatalf("decode batch envelope: %v", err)
	}

	expectedBatch, err := manifest.Batch("batch-0001")
	if err != nil {
		t.Fatalf("select expected batch: %v", err)
	}

	if err := validateBatchArtifact(manifest, expectedBatch, prepared.Envelope, prepared.Detail); err != nil {
		t.Fatalf("validate prepared artifact: %v", err)
	}

	normalized, detail, err := NormalizeBatchEnvelope(manifest, "batch-0001", run, "", envelopeData, prepared.Detail, operation.StepSuccess, occurredAt)
	if err != nil {
		t.Fatalf("normalize batch envelope: %v", err)
	}

	if normalized.EventID != prepared.Envelope.EventID || normalized.Status != operation.StatusRunning || normalized.Outcome != "" || !bytes.Equal(detail, prepared.Detail) {
		t.Fatal("valid batch envelope or detail changed during normalization")
	}
}

func TestBatchEnvelopeBoundsClassificationEvidence(t *testing.T) {
	_, result := assessedEnvelopeInput(t)

	evidence := make([]string, 8)
	for index := range evidence {
		evidence[index] = strings.Repeat("x", 2000)
	}

	result.Repositories[0].Assessments[0].Classification.Evidence = evidence

	prepared, err := BuildBatchEnvelope(result, envelopeTestRun(), time.Now())
	if err != nil {
		t.Fatalf("build evidence-bounded envelope: %v", err)
	}

	classification := prepared.Envelope.ScanBatch.Repositories[0].Classifications[0]
	if len(classification.Evidence) != operation.MaxClassificationEvidence {
		t.Fatalf("evidence lines = %d, want %d", len(classification.Evidence), operation.MaxClassificationEvidence)
	}

	for _, line := range classification.Evidence {
		if utf8.RuneCountInString(line) > operation.MaxClassificationEvidenceRunes || !operation.IsDiagnostic(line) {
			t.Fatal("evidence line exceeds its budget or is not redacted")
		}
	}
}

func TestBatchEnvelopeMarksOverflowRepositoryIncomplete(t *testing.T) {
	_, result := assessedEnvelopeInput(t)

	workflows, _ := result.Repositories[0].Observation["workflows"].([]any)
	for index := range 200 {
		workflows = append(workflows, map[string]any{
			"repo": "snapcrafters/example", "id": index + 1000, "name": strings.Repeat("x", 2000),
			"path": ".github/workflows/release.yml", "state": "active",
			"html_url": "https://github.com/snapcrafters/example/actions/workflows/release.yml",
		})
	}

	result.Repositories[0].Observation["workflows"] = workflows

	redacted, err := redactObservation(result.Repositories[0].Observation)
	if err != nil {
		t.Fatalf("fingerprint overflow observation: %v", err)
	}

	result.Repositories[0].Observation = redacted

	prepared, err := BuildBatchEnvelope(result, envelopeTestRun(), time.Now())
	if err != nil {
		t.Fatalf("build overflow envelope: %v", err)
	}

	repository := prepared.Envelope.ScanBatch.Repositories[0]
	if repository.Complete || repository.Reason == "" || repository.Observation != nil ||
		len(repository.Findings) != 0 || len(repository.Classifications) != 0 ||
		prepared.Envelope.Status != operation.StatusRunning || prepared.Envelope.Outcome != "" {
		t.Fatalf("overflow repository was not marked incomplete: %#v", repository)
	}

	detail, err := DecodeBatchResult(prepared.Detail)
	if err != nil || detail.Repositories[0].Complete {
		t.Fatalf("detail does not share incomplete coverage: %#v, %v", detail, err)
	}
}

func TestNormalizeBatchEnvelopeSynthesizesRunningWorkerError(t *testing.T) {
	manifest, _ := assessedEnvelopeInput(t)
	run := envelopeTestRun()

	envelope, detail, err := NormalizeBatchEnvelope(manifest, "batch-0001", run, "", nil, nil, operation.StepFailure, time.Now())
	if err != nil {
		t.Fatalf("normalize missing worker output: %v", err)
	}

	if envelope.Status != operation.StatusRunning || envelope.Outcome != "" || envelope.RecordedBy != nil || detail != nil {
		t.Fatalf("missing worker output produced a terminal or detailed event: %#v", envelope)
	}

	if len(envelope.ScanBatch.Repositories) != 1 || envelope.ScanBatch.Repositories[0].Complete ||
		!strings.Contains(envelope.ScanBatch.Repositories[0].Reason, "worker-error") {
		t.Fatalf("missing worker output did not preserve expected incomplete coverage: %#v", envelope.ScanBatch)
	}
}

func TestNormalizeBatchEnvelopeRejectsDetailDigestTampering(t *testing.T) {
	manifest, result := assessedEnvelopeInput(t)
	run := envelopeTestRun()

	prepared, err := BuildBatchEnvelope(result, run, time.Now())
	if err != nil {
		t.Fatalf("build batch envelope: %v", err)
	}

	envelopeData, err := EncodeEnvelope(prepared.Envelope)
	if err != nil {
		t.Fatalf("encode batch envelope: %v", err)
	}

	tamperedDetail := append(bytes.Clone(prepared.Detail), ' ')

	normalized, detail, err := NormalizeBatchEnvelope(manifest, "batch-0001", run, "", envelopeData, tamperedDetail, operation.StepSuccess, time.Now())
	if err != nil {
		t.Fatalf("normalize tampered detail: %v", err)
	}

	if normalized.Status != operation.StatusRunning || normalized.Outcome != "" || normalized.ScanBatch == nil || detail != nil {
		t.Fatalf("tampered detail was accepted: %#v", normalized)
	}

	for _, repository := range normalized.ScanBatch.Repositories {
		if repository.Complete || !strings.Contains(repository.Reason, "worker-error") {
			t.Fatalf("tampered detail did not produce incomplete worker-error coverage: %#v", repository)
		}
	}
}

func TestBoundedDiagnosticIsRedactedAndBounded(t *testing.T) {
	hegel.Test(t, func(ht *hegel.T) {
		secret := "ghp_" + hegel.Draw(ht, hegel.FromRegex(`[A-Za-z0-9]{36}`, true))
		input := hegel.Draw(ht, hegel.Text().MaxSize(600)) + secret + strings.Repeat("x", 600)
		bounded := boundedDiagnostic(input, operation.MaxClassificationEvidenceRunes)

		if utf8.RuneCountInString(bounded) > operation.MaxClassificationEvidenceRunes ||
			strings.Contains(bounded, secret) || !operation.IsDiagnostic(bounded) {
			ht.Fatalf("bounded diagnostic failed: runes=%d contains=%t diagnostic=%t bounded=%q", utf8.RuneCountInString(bounded), strings.Contains(bounded, secret), operation.IsDiagnostic(bounded), bounded)
		}
	})
}
