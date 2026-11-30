package collection

import (
	"bytes"
	"crypto/sha256"
	"encoding/hex"
	"encoding/json"
	"fmt"
	"slices"
	"strconv"
	"strings"
	"time"
	"unicode/utf8"

	"github.com/clwsgruk/snapforge/internal/features/triage"
	"github.com/clwsgruk/snapforge/internal/harness"
	"github.com/clwsgruk/snapforge/internal/observation"
	"github.com/clwsgruk/snapforge/internal/operation"
)

const (
	batchEvidenceKind         = "scan-batch"
	truncatedReason           = "…[truncated]"
	maxRepositoryScanBytes    = operation.MaxRepositoryScanBytes
	maxRepositorySummaryRunes = operation.MaxRecordSummaryRunes
)

// PreparedBatch contains a typed envelope and the exact digest-bound detail artifact.
type PreparedBatch struct {
	Envelope operation.Envelope
	Detail   []byte
	Result   BatchResult
}

// BatchArtifact is one verified envelope/detail pair loaded during fan-in.
type BatchArtifact struct {
	Envelope operation.Envelope
	Detail   *BatchResult
}

// BuildBatchEnvelope projects a collected batch to the typed contract, marks
// oversized results incomplete, and binds the redacted detail artifact by digest.
func BuildBatchEnvelope(result BatchResult, run operation.Run, occurredAt time.Time) (PreparedBatch, error) {
	if err := result.Validate(); err != nil {
		return PreparedBatch{}, err
	}

	if run.Attempt != result.RunAttempt || result.ScanID != scanOperationID(run) || run.Workflow != "monitor.yml" {
		return PreparedBatch{}, fmt.Errorf("%w: batch does not match its monitor run", ErrInvalidBatch)
	}

	occurredAt = occurredAt.UTC().Truncate(time.Second)
	section := operation.ScanBatchResult{
		ScanID:               result.ScanID,
		InventoryDigest:      result.InventoryDigest,
		RunAttempt:           result.RunAttempt,
		BatchID:              result.BatchID,
		ExpectedRepositories: batchRepositoryNames(result),
		Repositories:         make([]operation.RepositoryScan, len(result.Repositories)),
	}

	for index := range result.Repositories {
		projected, err := projectBatchRepository(result.Repositories[index])
		if err != nil {
			return PreparedBatch{}, err
		}

		if len(projected.Findings) > operation.MaxRepositoryFindings || len(projected.Classifications) > operation.MaxRepositoryClassifications {
			markRepositoryIncomplete(&result.Repositories[index], "repository exceeded finding or classification limits")
			projected = incompleteBatchRepository(result.Repositories[index])
		} else if repositoryScanSize(projected) > maxRepositoryScanBytes {
			markRepositoryIncomplete(&result.Repositories[index], "repository result exceeded the 24 KiB repository budget")
			projected = incompleteBatchRepository(result.Repositories[index])
		}

		section.Repositories[index] = projected
	}

	for batchSectionSize(section) > operation.MaxScanBatchBytes {
		index := largestCompleteRepository(section.Repositories)
		if index < 0 {
			return PreparedBatch{}, fmt.Errorf("%w: batch metadata exceeds the section budget", ErrInvalidBatch)
		}

		markRepositoryIncomplete(&result.Repositories[index], "repository result exceeded the 256 KiB batch budget")
		section.Repositories[index] = incompleteBatchRepository(result.Repositories[index])
	}

	if err := section.Validate(); err != nil {
		return PreparedBatch{}, fmt.Errorf("validate scan batch section: %w", err)
	}

	detail, err := result.Encode()
	if err != nil {
		return PreparedBatch{}, err
	}

	operationID := scanEnvelopeOperationID(result.ScanID)
	digest := sha256.Sum256(detail)
	runCopy := run

	envelope := operation.Envelope{
		SchemaVersion: operation.SchemaVersion,
		EventID:       scanEventID(operationID+":"+result.BatchID, run),
		OperationID:   operationID,
		Kind:          operation.KindScan,
		Run:           &runCopy,
		Status:        operation.StatusRunning,
		OccurredAt:    occurredAt,
		ScanBatch:     &section,
		Evidence: []operation.EvidenceRef{{
			Name:       batchArtifactName(run, result.BatchID),
			Kind:       batchEvidenceKind,
			Digest:     "sha256:" + hex.EncodeToString(digest[:]),
			RunID:      run.ID,
			RunAttempt: run.Attempt,
			ExpiresAt:  occurredAt.Add(60 * 24 * time.Hour),
			Redacted:   true,
		}},
	}
	if err := envelope.Validate(); err != nil {
		return PreparedBatch{}, fmt.Errorf("validate batch envelope: %w", err)
	}

	return PreparedBatch{Envelope: envelope, Detail: detail, Result: result}, nil
}

// NormalizeBatchEnvelope validates worker output against independently known
// dispatch, manifest and detail bindings. Any failure becomes a worker-error
// envelope with no detail artifact, never a claimed batch result.
func NormalizeBatchEnvelope(manifest Manifest, batchID string, run operation.Run, requestID string, envelopeData, detailData []byte, stepOutcome operation.StepOutcome, occurredAt time.Time) (operation.Envelope, []byte, error) {
	if manifest.ScanID != scanOperationID(run) || run.Workflow != "monitor.yml" {
		return operation.Envelope{}, nil, fmt.Errorf("%w: manifest does not match monitor run", ErrInvalidManifest)
	}

	batch, err := manifest.Batch(batchID)
	if err != nil {
		return operation.Envelope{}, nil, err
	}

	envelope, normalizeErr := operation.Decode(envelopeData)
	if normalizeErr == nil {
		normalizeErr = validateRunningBatchEnvelope(manifest, batchID, run, requestID, envelope)
	}

	if normalizeErr == nil {
		normalizeErr = validateBatchArtifact(manifest, batch, envelope, detailData)
	}

	if normalizeErr != nil {
		return workerErrorBatchEnvelope(manifest, batch, run, requestID, stepOutcome, occurredAt)
	}

	if err := envelope.Validate(); err != nil {
		return operation.Envelope{}, nil, fmt.Errorf("validate normalized batch envelope: %w", err)
	}

	return envelope, detailData, nil
}

func validateRunningBatchEnvelope(manifest Manifest, batchID string, run operation.Run, requestID string, envelope operation.Envelope) error {
	if envelope.OperationID != scanEnvelopeOperationID(manifest.ScanID) || envelope.Kind != operation.KindScan || run.Workflow != "monitor.yml" ||
		envelope.Status != operation.StatusRunning || envelope.Outcome != "" || envelope.OperatorRetryAllowed ||
		envelope.EventID != scanEventID(scanEnvelopeOperationID(manifest.ScanID)+":"+batchID, run) || envelope.Run == nil || *envelope.Run != run ||
		envelope.RecordedBy != nil || envelope.RepairIteration != 0 || envelope.Subject != (operation.Subject{}) ||
		envelope.Lineage != (operation.Lineage{}) || envelope.RequestID != requestID {
		return fmt.Errorf("%w: running batch envelope does not match its dispatch", ErrInvalidBatch)
	}

	return nil
}

func workerErrorBatchEnvelope(manifest Manifest, batch Batch, run operation.Run, requestID string, stepOutcome operation.StepOutcome, occurredAt time.Time) (operation.Envelope, []byte, error) {
	reason := "worker-error: batch result unavailable or invalid"
	if stepOutcome != "" {
		reason += "; step outcome " + string(stepOutcome)
	}

	section := operation.ScanBatchResult{
		ScanID:               manifest.ScanID,
		InventoryDigest:      manifest.Inventory.Digest,
		RunAttempt:           run.Attempt,
		BatchID:              batch.ID,
		ExpectedRepositories: slices.Clone(batch.Repositories),
		Repositories:         make([]operation.RepositoryScan, len(batch.Repositories)),
	}
	for index, repository := range batch.Repositories {
		section.Repositories[index] = operation.RepositoryScan{
			Repository: repository,
			Complete:   false,
			Reason:     "worker-error: batch result unavailable or invalid",
		}
	}

	runCopy := run

	envelope := operation.Envelope{
		SchemaVersion: operation.SchemaVersion,
		EventID:       scanEventID(scanEnvelopeOperationID(manifest.ScanID)+":"+batch.ID, run),
		OperationID:   scanEnvelopeOperationID(manifest.ScanID),
		Kind:          operation.KindScan,
		Run:           &runCopy,
		RequestID:     requestID,
		Status:        operation.StatusRunning,
		Reason:        boundedDiagnostic(reason, operation.MaxRepositoryReasonRunes),
		OccurredAt:    occurredAt.UTC().Truncate(time.Second),
		ScanBatch:     &section,
	}
	if err := envelope.Validate(); err != nil {
		return operation.Envelope{}, nil, fmt.Errorf("validate worker-error batch envelope: %w", err)
	}

	return envelope, nil, nil
}

func validateBatchArtifact(manifest Manifest, expected Batch, envelope operation.Envelope, detailData []byte) error {
	section := envelope.ScanBatch
	if section == nil || section.ScanID != manifest.ScanID || section.InventoryDigest != manifest.Inventory.Digest ||
		section.BatchID != expected.ID || section.RunAttempt != envelope.Run.Attempt ||
		!slices.Equal(section.ExpectedRepositories, expected.Repositories) {
		return fmt.Errorf("%w: scan_batch does not match its manifest", ErrInvalidBatch)
	}

	return validateDetailArtifact(envelope, expected.Repositories, detailData)
}

func validateDetailArtifact(envelope operation.Envelope, expectedRepositories []string, detailData []byte) error {
	section := envelope.ScanBatch
	if section == nil || envelope.Run == nil {
		return fmt.Errorf("%w: detail has no batch section or run", ErrInvalidBatch)
	}

	result, err := DecodeBatchResult(detailData)
	if err != nil {
		return err
	}

	if result.ScanID != section.ScanID || result.BatchID != section.BatchID || result.RunAttempt != section.RunAttempt ||
		result.InventoryDigest != section.InventoryDigest || !result.matchesRepositories(expectedRepositories) {
		return fmt.Errorf("%w: detail does not match scan_batch", ErrInvalidBatch)
	}

	digest := sha256.Sum256(detailData)
	digestText := "sha256:" + hex.EncodeToString(digest[:])

	evidenceMatches := slices.ContainsFunc(envelope.Evidence, func(evidence operation.EvidenceRef) bool {
		return evidence.Name == batchArtifactName(*envelope.Run, section.BatchID) && evidence.Kind == batchEvidenceKind &&
			evidence.Digest == digestText && evidence.RunID == envelope.Run.ID && evidence.RunAttempt == envelope.Run.Attempt && evidence.Redacted
	})
	if !evidenceMatches {
		return fmt.Errorf("%w: detail digest evidence is missing or mismatched", ErrInvalidBatch)
	}

	if len(result.Repositories) != len(section.Repositories) {
		return fmt.Errorf("%w: detail coverage differs from scan_batch", ErrInvalidBatch)
	}

	for index, repository := range result.Repositories {
		projected := section.Repositories[index]
		if projected.Repository != repository.Repository || projected.Complete != repository.Complete {
			return fmt.Errorf("%w: detail repository coverage differs", ErrInvalidBatch)
		}

		if !repository.Complete && projected.Reason != boundedDiagnostic(repository.Error, operation.MaxRepositoryReasonRunes) {
			return fmt.Errorf("%w: incomplete detail reason differs", ErrInvalidBatch)
		}
	}

	return nil
}

func projectBatchRepository(result RepositoryResult) (operation.RepositoryScan, error) {
	if !result.Complete {
		return incompleteBatchRepository(result), nil
	}

	data, err := json.Marshal(result.Observation)
	if err != nil {
		return operation.RepositoryScan{}, fmt.Errorf("encode repository observation: %w", err)
	}

	var observed observation.Observation
	if err := json.Unmarshal(data, &observed); err != nil {
		return operation.RepositoryScan{}, fmt.Errorf("decode repository observation: %w", err)
	}

	observed.Repositories = []string{result.Repository}

	findings := slices.Clone(result.Findings)
	for index := range findings {
		findings[index].Summary = boundedDiagnostic(findings[index].Summary, maxRepositorySummaryRunes)
	}

	classifications := make([]harness.Classification, len(result.Assessments))
	for index, assessment := range result.Assessments {
		classifications[index] = assessment.Classification
		classifications[index].Summary = boundedDiagnostic(classifications[index].Summary, maxRepositorySummaryRunes)
		classifications[index].Evidence = boundedEvidence(classifications[index].Evidence)
	}

	sources, err := classificationSources(result)
	if err != nil {
		return operation.RepositoryScan{}, err
	}

	return operation.RepositoryScan{
		Repository:            result.Repository,
		Complete:              true,
		Observation:           &observed,
		Findings:              findings,
		Classifications:       classifications,
		ClassificationSources: sources,
	}, nil
}

func incompleteBatchRepository(result RepositoryResult) operation.RepositoryScan {
	return operation.RepositoryScan{
		Repository: result.Repository,
		Complete:   false,
		Reason:     boundedDiagnostic(result.Error, operation.MaxRepositoryReasonRunes),
	}
}

func markRepositoryIncomplete(result *RepositoryResult, reason string) {
	result.Complete = false
	result.Error = reason
	result.ObservationRef = ""
	result.Observation = nil
	result.Findings = []harness.Finding{}
	result.Assessments = []triage.Assessment{}
}

func largestCompleteRepository(repositories []operation.RepositoryScan) int {
	largest, largestSize := -1, -1

	for index, repository := range repositories {
		if !repository.Complete {
			continue
		}

		data, err := json.Marshal(repository)
		if err != nil {
			continue
		}

		if len(data) > largestSize {
			largest, largestSize = index, len(data)
		}
	}

	return largest
}

func repositoryScanSize(repository operation.RepositoryScan) int {
	data, err := json.Marshal(repository)
	if err != nil {
		return maxRepositoryScanBytes + 1
	}

	return len(data)
}

func batchSectionSize(section operation.ScanBatchResult) int {
	data, err := json.Marshal(section)
	if err != nil {
		return operation.MaxScanBatchBytes + 1
	}

	return len(data)
}

func boundedEvidence(evidence []string) []string {
	if len(evidence) > operation.MaxClassificationEvidence {
		evidence = evidence[:operation.MaxClassificationEvidence]
	}

	result := make([]string, len(evidence))
	for index, line := range evidence {
		result[index] = boundedDiagnostic(line, operation.MaxClassificationEvidenceRunes)
	}

	return result
}

func boundedDiagnostic(value string, limit int) string {
	for range 8 {
		value = redactedDiagnostic(value)
		if utf8.RuneCountInString(value) <= limit {
			return value
		}

		runes := []rune(value)
		markerLength := utf8.RuneCountInString(truncatedReason)
		value = string(runes[:limit-markerLength]) + truncatedReason
	}

	return "[diagnostic withheld]"
}

func batchRepositoryNames(result BatchResult) []string {
	names := make([]string, len(result.Repositories))
	for index, repository := range result.Repositories {
		names[index] = repository.Repository
	}

	return names
}

func scanOperationID(run operation.Run) string {
	return operation.ScanIDForRun(run.ID)
}

func scanEnvelopeOperationID(scanID string) string {
	return "op-" + scanID
}

func batchArtifactName(run operation.Run, batchID string) string {
	return "monitor-" + strconv.FormatInt(run.ID, 10) + "-attempt-" + strconv.Itoa(run.Attempt) + "-batch-" + batchID
}

func scanEventID(operationID string, run operation.Run) string {
	hash := sha256.Sum256([]byte(strings.Join([]string{
		operationID, run.Repository, run.Workflow, strconv.FormatInt(run.ID, 10), strconv.Itoa(run.Attempt),
	}, "\x00")))

	return "evt-" + hex.EncodeToString(hash[:16])
}

// EncodeEnvelope validates and canonically encodes one operation envelope.
// Coverage batches without a result omit their optional attempt and digest.
func EncodeEnvelope(envelope operation.Envelope) ([]byte, error) {
	if err := envelope.Validate(); err != nil {
		return nil, err
	}

	var (
		data []byte
		err  error
	)
	if envelope.Scan != nil {
		data, err = marshalCoverageEnvelope(envelope)
	} else {
		data, err = json.MarshalIndent(envelope, "", "  ")
	}

	if err != nil {
		return nil, fmt.Errorf("encode operation envelope: %w", err)
	}

	if len(data) > operation.MaxEnvelopeBytes {
		return nil, fmt.Errorf("%w: encoded envelope is too large", operation.ErrInvalid)
	}

	return append(data, '\n'), nil
}

func marshalCoverageEnvelope(envelope operation.Envelope) ([]byte, error) {
	encoded, err := json.Marshal(envelope)
	if err != nil {
		return nil, err
	}

	decoder := json.NewDecoder(bytes.NewReader(encoded))
	decoder.UseNumber()

	var document map[string]any
	if err := decoder.Decode(&document); err != nil {
		return nil, err
	}

	scan, ok := document["scan"].(map[string]any)
	if !ok {
		return nil, fmt.Errorf("%w: coverage JSON has no scan object", operation.ErrInvalid)
	}

	batches, ok := scan["batches"].([]any)
	if !ok || len(batches) != len(envelope.Scan.Batches) {
		return nil, fmt.Errorf("%w: coverage JSON batch shape differs", operation.ErrInvalid)
	}

	for index, raw := range batches {
		batch, ok := raw.(map[string]any)
		if !ok {
			return nil, fmt.Errorf("%w: coverage JSON batch is not an object", operation.ErrInvalid)
		}

		if len(envelope.Scan.Batches[index].ReturnedRepositories) == 0 {
			delete(batch, "run_attempt")
			delete(batch, "result_digest")
		}
	}

	return json.MarshalIndent(document, "", "  ")
}
