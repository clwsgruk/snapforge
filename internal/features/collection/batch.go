package collection

import (
	"bytes"
	"context"
	"encoding/json"
	"errors"
	"fmt"
	"io"
	"maps"
	"slices"
	"strings"
	"time"

	"github.com/clwsgruk/snapforge/internal/features/triage"
	"github.com/clwsgruk/snapforge/internal/harness"
	"github.com/clwsgruk/snapforge/internal/operation"
)

const (
	// BatchSchemaVersion identifies one stateless worker result.
	BatchSchemaVersion = "snapforge-scan-batch-v1"
	// MaxBatchBytes bounds a decoded per-batch artifact.
	MaxBatchBytes = 32 << 20
)

var (
	// ErrInvalidBatch reports a result that is malformed or not bound to its dispatch.
	ErrInvalidBatch = errors.New("invalid scan batch result")
	// ErrInvalidWorkerOutcome reports an unrecognized Actions step outcome.
	ErrInvalidWorkerOutcome = errors.New("invalid worker step outcome")
)

// RepositoryResult is the redacted observation and stable finding set for one
// expected repository. Complete is false when any acquisition or decoding gap
// makes absence unsafe; reducers must then retain previous unresolved findings.
type RepositoryResult struct {
	Repository     string              `json:"repository"`
	Complete       bool                `json:"complete"`
	CollectedAt    time.Time           `json:"collected_at,omitzero"`
	ObservationRef string              `json:"observation_ref,omitempty"`
	Observation    map[string]any      `json:"observation,omitempty"`
	Findings       []harness.Finding   `json:"findings"`
	Assessments    []triage.Assessment `json:"assessments"`
	Error          string              `json:"error,omitempty"`
}

// BatchResult binds all repository observations to the immutable manifest and
// the original Actions run attempt. It contains no credentials or raw diagnostics.
type BatchResult struct {
	SchemaVersion   string             `json:"schema_version"`
	ScanID          string             `json:"scan_id"`
	BatchID         string             `json:"batch_id"`
	InventoryDigest string             `json:"inventory_digest"`
	RunAttempt      int                `json:"run_attempt"`
	StepOutcome     string             `json:"step_outcome"`
	StartedAt       time.Time          `json:"started_at"`
	CompletedAt     time.Time          `json:"completed_at"`
	Repositories    []RepositoryResult `json:"repositories"`
	Error           string             `json:"error,omitempty"`
}

// CollectBatch observes each repository independently. One repository failure
// does not discard successful siblings or abort the remaining batch.
func (s *Service) CollectBatch(ctx context.Context, manifest Manifest, batchID string, runAttempt int, options Options, classifier *triage.Service) (BatchResult, error) {
	if classifier == nil {
		return BatchResult{}, fmt.Errorf("%w: deterministic classifier is required", ErrInvalidBatch)
	}

	batch, err := manifest.Batch(batchID)
	if err != nil {
		return BatchResult{}, err
	}

	if runAttempt < 1 {
		return BatchResult{}, fmt.Errorf("%w: run attempt must be positive", ErrInvalidBatch)
	}

	startedAt := s.now().UTC().Truncate(time.Second)
	result := BatchResult{
		SchemaVersion:   BatchSchemaVersion,
		ScanID:          manifest.ScanID,
		BatchID:         batch.ID,
		InventoryDigest: manifest.Inventory.Digest,
		RunAttempt:      runAttempt,
		StepOutcome:     "success",
		StartedAt:       startedAt,
		Repositories:    make([]RepositoryResult, 0, len(batch.Repositories)),
	}
	options = batchOptions(options)

	for _, repository := range batch.Repositories {
		if err := ctx.Err(); err != nil {
			return BatchResult{}, err
		}

		repositoryResult := RepositoryResult{
			Repository:  repository,
			Findings:    []harness.Finding{},
			Assessments: []triage.Assessment{},
		}
		name := strings.TrimPrefix(repository, "snapcrafters/")

		observation, collectedAt, observeErr := s.observeRepository(ctx, options, name)
		if err := ctx.Err(); err != nil {
			return BatchResult{}, err
		}

		if observeErr != nil {
			repositoryResult.Error = "repository observation could not be completed"
			result.Repositories = append(result.Repositories, repositoryResult)

			continue
		}

		observation["repositories"] = []any{repository}

		redacted, redactErr := redactObservation(observation)
		if redactErr != nil {
			repositoryResult.Error = "repository observation could not be redacted"
			result.Repositories = append(result.Repositories, repositoryResult)

			continue
		}

		observedAt := collectedAt.UTC().Truncate(time.Second)

		repositoryResult.CollectedAt = observedAt
		repositoryResult.ObservationRef = observationReference(manifest, batch.ID, repository)
		repositoryResult.Observation = redacted

		repositoryResult.Complete = collectorErrors(redacted) == 0
		if !repositoryResult.Complete {
			repositoryResult.Error = "repository observation is incomplete"
		}

		findings, findingErr := ExtractFindings(repository, repositoryResult.ObservationRef, redacted, observedAt)
		if findingErr != nil {
			repositoryResult.Complete = false
			repositoryResult.Error = "repository findings could not be decoded"
		} else {
			repositoryResult.Findings = findings

			repositoryResult.Assessments, findingErr = assessFailedRuns(ctx, classifier, findings, redacted, repositoryResult.ObservationRef, observedAt)
			if findingErr != nil {
				repositoryResult.Complete = false
				repositoryResult.Error = "repository findings could not be classified"
			}
		}

		result.Repositories = append(result.Repositories, repositoryResult)
	}

	result.CompletedAt = s.now().UTC().Truncate(time.Second)

	return result, nil
}

func batchOptions(options Options) Options {
	if options.FailedLogLines <= 0 {
		options.FailedLogLines = 80
	}

	if options.FailedAnnotationLimit <= 0 {
		options.FailedAnnotationLimit = 20
	}

	if options.RunsPerRepository <= 0 {
		options.RunsPerRepository = 20
	}

	if options.WorkflowRunsPerWorkflow <= 0 {
		options.WorkflowRunsPerWorkflow = 10
	}

	options.DryRun = false

	return options
}

func observationReference(manifest Manifest, batchID, repository string) string {
	return "scan:" + manifest.ScanID + ":" + batchID + ":" + repository
}

func collectorErrors(observation map[string]any) int {
	errorsFound, _ := observation["collector_errors"].([]any)

	return len(errorsFound)
}

// NormalizeBatchResult accepts a result only when the worker step succeeded and
// every dispatch binding matches. All other outcomes synthesize a worker-error
// result with every expected repository incomplete.
func NormalizeBatchResult(manifest Manifest, batchID string, runAttempt int, data []byte, stepOutcome string, occurredAt time.Time) (BatchResult, error) {
	batch, err := manifest.Batch(batchID)
	if err != nil {
		return BatchResult{}, err
	}

	if !validStepOutcome(stepOutcome) || runAttempt < 1 {
		return BatchResult{}, ErrInvalidWorkerOutcome
	}

	if stepOutcome == "success" {
		result, decodeErr := DecodeBatchResult(data)
		if decodeErr == nil && result.ScanID == manifest.ScanID && result.BatchID == batchID &&
			result.InventoryDigest == manifest.Inventory.Digest && result.RunAttempt == runAttempt && result.StepOutcome == "success" &&
			result.matchesRepositories(batch.Repositories) {
			return result, nil
		}
	}

	repositories := make([]RepositoryResult, 0, len(batch.Repositories))
	for _, repository := range batch.Repositories {
		repositories = append(repositories, RepositoryResult{
			Repository:  repository,
			Findings:    []harness.Finding{},
			Assessments: []triage.Assessment{},
			Error:       "batch worker did not return a valid result",
		})
	}

	return BatchResult{
		SchemaVersion:   BatchSchemaVersion,
		ScanID:          manifest.ScanID,
		BatchID:         batch.ID,
		InventoryDigest: manifest.Inventory.Digest,
		RunAttempt:      runAttempt,
		StepOutcome:     stepOutcome,
		StartedAt:       occurredAt.UTC().Truncate(time.Second),
		CompletedAt:     occurredAt.UTC().Truncate(time.Second),
		Repositories:    repositories,
		Error:           operation.Diagnostic("worker-error: batch result unavailable or invalid; step outcome " + stepOutcome),
	}, nil
}

func validStepOutcome(outcome string) bool {
	return outcome == "success" || outcome == "failure" || outcome == "cancelled" || outcome == "skipped"
}

func (r BatchResult) matchesRepositories(expected []string) bool {
	if len(r.Repositories) != len(expected) {
		return false
	}

	for index, repository := range r.Repositories {
		if repository.Repository != expected[index] {
			return false
		}
	}

	return true
}

// Complete reports whether every expected observation can authorize absence.
func (r BatchResult) Complete() bool {
	if r.Error != "" {
		return false
	}

	return !slices.ContainsFunc(r.Repositories, func(repository RepositoryResult) bool {
		return !repository.Complete
	})
}

// Encode validates and canonically encodes a redacted batch result.
func (r BatchResult) Encode() ([]byte, error) {
	if err := r.Validate(); err != nil {
		return nil, err
	}

	data, err := json.MarshalIndent(r, "", "  ")
	if err != nil {
		return nil, fmt.Errorf("encode scan batch: %w", err)
	}

	return append(data, '\n'), nil
}

// DecodeBatchResult strictly decodes a batch and verifies its intrinsic shape,
// redaction fixed point and observation fingerprints. Dispatch bindings are
// checked separately by NormalizeBatchResult or reconcile.
func DecodeBatchResult(data []byte) (BatchResult, error) {
	if len(bytes.TrimSpace(data)) == 0 || len(data) > MaxBatchBytes {
		return BatchResult{}, fmt.Errorf("%w: empty or oversized artifact", ErrInvalidBatch)
	}

	decoder := json.NewDecoder(bytes.NewReader(data))
	decoder.DisallowUnknownFields()
	decoder.UseNumber()

	var result BatchResult
	if err := decoder.Decode(&result); err != nil {
		return BatchResult{}, fmt.Errorf("%w: decode: %w", ErrInvalidBatch, err)
	}

	if _, err := decoder.Token(); !errors.Is(err, io.EOF) {
		return BatchResult{}, fmt.Errorf("%w: trailing JSON value", ErrInvalidBatch)
	}

	if err := result.Validate(); err != nil {
		return BatchResult{}, err
	}

	return result, nil
}

// Validate checks batch timestamps, repository records and published redaction.
func (r BatchResult) Validate() error {
	var problems []string

	check := func(ok bool, message string) {
		if !ok {
			problems = append(problems, message)
		}
	}

	check(r.SchemaVersion == BatchSchemaVersion, "unrecognised schema_version")
	check(scanIdentifier.MatchString(r.ScanID), "invalid scan_id")
	check(scanIdentifier.MatchString(r.BatchID), "invalid batch_id")
	check(scanDigest.MatchString(r.InventoryDigest), "invalid inventory digest")
	check(r.RunAttempt > 0, "invalid run attempt")
	check(validStepOutcome(r.StepOutcome), "invalid step outcome")
	check(utcWholeSeconds(r.StartedAt) && utcWholeSeconds(r.CompletedAt) && !r.CompletedAt.Before(r.StartedAt), "invalid batch timestamps")
	check(operation.IsDiagnostic(r.Error), "batch error is not redacted")
	check(len(r.Repositories) > 0, "batch has no repositories")

	seen := make(map[string]bool)
	findingIDs := make(map[string]bool)
	classificationIDs := make(map[string]bool)

	for _, repository := range r.Repositories {
		check(contentsRepositoryName(repository.Repository), "invalid repository")
		check(!seen[repository.Repository], "duplicate repository")
		seen[repository.Repository] = true
		check(operation.IsDiagnostic(repository.Error), "repository error is not redacted")
		check(repository.Complete || repository.Error != "", "incomplete repository requires a reason")
		check(repository.CollectedAt.IsZero() || utcWholeSeconds(repository.CollectedAt), "collected_at is not whole-second UTC")
		check(repository.CollectedAt.IsZero() || !repository.CollectedAt.Before(r.StartedAt), "observation predates batch")
		check(repository.Findings != nil, "findings must be an array")
		check(repository.Assessments != nil, "assessments must be an array")
		check(validAssessments(repository), "assessments are not bound to the repository findings")

		for _, finding := range repository.Findings {
			check(validFinding(repository, finding), "finding is invalid or not bound to its repository")
			check(!findingIDs[finding.ID], "finding ID is duplicated across the batch")
			findingIDs[finding.ID] = true
		}

		for _, assessment := range repository.Assessments {
			id := assessment.Classification.ID
			check(scanIdentifier.MatchString(id) && !classificationIDs[id], "classification ID is invalid or duplicated")
			classificationIDs[id] = true
		}

		if repository.Observation != nil {
			check(redactionFixedPoint(repository.Observation), "observation is not redacted or has the wrong fingerprint")
			check(observationScope(repository), "observation crosses its repository boundary or timestamp")
		}

		if repository.Complete {
			check(repository.Error == "" && repository.Observation != nil && repository.ObservationRef != "" && utcWholeSeconds(repository.CollectedAt), "complete repository lacks an observation")
		}
	}

	if len(problems) != 0 {
		return fmt.Errorf("%w: %s", ErrInvalidBatch, strings.Join(problems, "; "))
	}

	return nil
}

func observationScope(repository RepositoryResult) bool {
	if repository.Observation["repository"] != repository.Repository ||
		repository.Observation["collected_at"] != repository.CollectedAt.Format(time.RFC3339) {
		return false
	}

	repositories, ok := repository.Observation["repositories"].([]any)

	return ok && len(repositories) == 1 && repositories[0] == repository.Repository
}

func redactionFixedPoint(observation map[string]any) bool {
	original, err := json.Marshal(observation)
	if err != nil {
		return false
	}

	redacted, err := redactObservation(maps.Clone(observation))
	if err != nil {
		return false
	}

	canonical, err := json.Marshal(redacted)

	return err == nil && bytes.Equal(original, canonical)
}
