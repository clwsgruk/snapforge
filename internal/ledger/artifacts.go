package ledger

import (
	"archive/zip"
	"bytes"
	"context"
	"errors"
	"fmt"
	"io"
	"net/http"
	"slices"
	"strings"
	"time"

	"github.com/clwsgruk/snapforge/internal/operation"
	"github.com/clwsgruk/snapforge/internal/snapshot"
)

const (
	// EnvelopeArtifactPrefix identifies run-scoped publisher inputs.
	EnvelopeArtifactPrefix = "snapforge-envelope-"
	// ArtifactOverlap is the artifact-created_at overlap used for late uploads.
	ArtifactOverlap    = 7 * 24 * time.Hour
	maxCollectionPages = 100
)

var (
	// ErrArtifactBinding reports an envelope that does not match its trusted origin.
	ErrArtifactBinding = errors.New("envelope artifact origin binding failed")
	errArtifactShape   = errors.New("envelope artifact must contain exactly envelope.json")
)

// Collection contains accepted events, quarantined artifacts and the durable
// artifact cursor to commit atomically.
type Collection struct {
	Events      []operation.Envelope
	Quarantined []QuarantineInput
	Cursor      *PublicationCursor
	Backlog     *snapshot.PublicationBacklog
}

// Collector drains the global newest-first artifact feed with time overlap.
type Collector struct {
	API     *GitAPI
	Overlap time.Duration
	Now     func() time.Time
}

// Collect returns every unexpired, previously unhandled artifact in the cursor
// window. Bad artifacts are quarantined; only API/transport failures abort.
func (c Collector) Collect(ctx context.Context, cursor *PublicationCursor) (Collection, error) {
	if c.API == nil {
		return Collection{}, errPublisherAPI
	}

	var (
		newest, collectedAt time.Time
		previous            []ArtifactCursorEntry
	)

	if cursor != nil {
		newest = cursor.ArtifactCreatedAt
		collectedAt = cursor.CollectedAt
		previous = cursor.AcknowledgedArtifacts
	}

	previousNewest := newest

	acknowledged := make(map[int64]bool, len(previous))
	for _, artifact := range previous {
		acknowledged[artifact.ID] = true
	}

	overlap := c.Overlap
	if overlap <= 0 {
		overlap = ArtifactOverlap
	}

	cutoff := newest.Add(-overlap)
	result := Collection{}

	now := c.Now
	if now == nil {
		now = time.Now
	}

	observedAt := now().UTC()
	compared := make(map[string]bool)
	handled := make([]ArtifactCursorEntry, 0)

	var oldestUnprocessed time.Time

	pageLimitReached, retentionGap := false, false
	stop := false

	for page := 1; page <= maxCollectionPages && !stop; page++ {
		artifacts, more, err := c.API.listArtifacts(ctx, page)
		if err != nil {
			return Collection{}, err
		}

		for _, artifact := range artifacts {
			if artifact.CreatedAt.After(newest) {
				newest = artifact.CreatedAt
			}

			if artifact.Expired && strings.HasPrefix(artifact.Name, EnvelopeArtifactPrefix) && !acknowledged[artifact.ID] {
				retentionGap = true

				if oldestUnprocessed.IsZero() || artifact.CreatedAt.Before(oldestUnprocessed) {
					oldestUnprocessed = artifact.CreatedAt
				}
			}

			if artifact.CreatedAt.Before(cutoff) {
				stop = true

				continue
			}

			if artifact.Expired || !strings.HasPrefix(artifact.Name, EnvelopeArtifactPrefix) || acknowledged[artifact.ID] {
				continue
			}

			event, quarantine, err := c.collectArtifact(ctx, artifact, compared)
			if err != nil {
				return Collection{}, err
			}

			if event != nil {
				result.Events = append(result.Events, *event)
			}

			if quarantine != nil {
				result.Quarantined = append(result.Quarantined, *quarantine)
			}

			handled = append(handled, ArtifactCursorEntry{ID: artifact.ID, CreatedAt: artifact.CreatedAt})
		}

		if !more {
			break
		}

		if page == maxCollectionPages {
			pageLimitReached = true
			oldestUnprocessed = artifacts[len(artifacts)-1].CreatedAt

			break
		}
	}

	newCutoff := newest.Add(-overlap)

	acknowledgedArtifacts := make([]ArtifactCursorEntry, 0, len(previous)+len(handled))
	for _, artifact := range previous {
		if !artifact.CreatedAt.Before(newCutoff) {
			acknowledgedArtifacts = append(acknowledgedArtifacts, artifact)
		}
	}

	acknowledgedArtifacts = append(acknowledgedArtifacts, handled...)
	slices.SortFunc(acknowledgedArtifacts, func(left, right ArtifactCursorEntry) int {
		return compareInt64(left.ID, right.ID)
	})

	if !newest.Equal(previousNewest) || collectedAt.IsZero() {
		collectedAt = observedAt
	}

	if pageLimitReached || retentionGap {
		result.Backlog = &snapshot.PublicationBacklog{
			OldestUnprocessedAt: oldestUnprocessed,
			LagSeconds:          max(int64(observedAt.Sub(oldestUnprocessed).Seconds()), 0),
			PageLimitReached:    pageLimitReached,
			RetentionGap:        retentionGap,
		}
	}

	if newest.IsZero() {
		result.Cursor = nil

		return result, nil
	}

	result.Cursor = &PublicationCursor{
		SchemaVersion: RecordSchemaVersion, ArtifactCreatedAt: newest, CollectedAt: collectedAt,
		AcknowledgedArtifacts: acknowledgedArtifacts,
	}

	return result, nil
}

func (c Collector) collectArtifact(ctx context.Context, artifact actionsArtifact, compared map[string]bool) (*operation.Envelope, *QuarantineInput, error) {
	latest, err := c.API.workflowRun(ctx, artifact.WorkflowRun.ID, 0)
	if err != nil {
		if isStatus(err, http.StatusNotFound) {
			input := quarantineForArtifact(artifact, latest, err)

			return nil, &input, nil
		}

		return nil, nil, err
	}

	// An automatic effect's original attempt retains its own authority even
	// when a newer attempt has an unauthorized triggering actor. Authenticate
	// the claimed attempt after decoding the bounded envelope.
	if latest.Workflow != operation.AutomaticEffectWorkflow {
		if err := c.API.verifyRunCached(ctx, latest, compared); err != nil {
			if errors.Is(err, ErrArtifactBinding) {
				input := quarantineForArtifact(artifact, latest, err)

				return nil, &input, nil
			}

			return nil, nil, err
		}
	}

	data, err := c.API.downloadArtifact(ctx, artifact.ID)
	if err != nil {
		return nil, nil, err
	}

	members, err := readArtifactZIP(data)
	if err != nil {
		input := quarantineForArtifact(artifact, latest, err)

		return nil, &input, nil
	}

	event, err := c.normalizeArtifact(ctx, members["envelope.json"], artifact.Name, latest, compared)
	if err != nil {
		if errors.Is(err, ErrArtifactBinding) || isStatus(err, http.StatusNotFound) {
			input := quarantineForArtifact(artifact, latest, err)

			return nil, &input, nil
		}

		return nil, nil, err
	}

	return &event, nil, nil
}

func quarantineForArtifact(artifact actionsArtifact, run ActionsRun, cause error) QuarantineInput {
	kind, _ := kindForWorkflow(run.Workflow)

	input := QuarantineInput{
		ArtifactID: artifact.ID, EventID: strings.TrimPrefix(artifact.Name, EnvelopeArtifactPrefix),
		Kind: kind, Actor: auditActorForRun(run), OccurredAt: artifact.CreatedAt, Reason: operation.Diagnostic(cause.Error()),
	}
	if run.ID > 0 {
		input.Run = &operation.Run{Repository: run.Repository, Workflow: run.Workflow, ID: run.ID, Attempt: run.Attempt}
	}

	if expected, err := expectedForRun(run); err == nil {
		input.OperationID = expected.OperationID
	}

	return input
}

func readArtifactZIP(data []byte) (map[string][]byte, error) {
	archive, err := zip.NewReader(bytes.NewReader(data), int64(len(data)))
	if err != nil {
		return nil, fmt.Errorf("%w: %w", errArtifactShape, err)
	}

	var envelope []byte

	found := false

	for _, file := range archive.File {
		if file.FileInfo().IsDir() {
			continue
		}

		if file.Name != "envelope.json" || found {
			return nil, fmt.Errorf("%w: unexpected or duplicate member %s", errArtifactShape, file.Name)
		}

		found = true

		if file.UncompressedSize64 > uint64(operation.MaxEnvelopeBytes) {
			return nil, fmt.Errorf("%w: envelope exceeds %d bytes", errArtifactShape, operation.MaxEnvelopeBytes)
		}

		reader, err := file.Open()
		if err != nil {
			return nil, err
		}

		content, readErr := io.ReadAll(io.LimitReader(reader, operation.MaxEnvelopeBytes+1))

		closeErr := reader.Close()
		if readErr != nil || closeErr != nil || len(content) > operation.MaxEnvelopeBytes {
			return nil, fmt.Errorf("%w: cannot read envelope.json", errArtifactShape)
		}

		envelope = content
	}

	if !found {
		return nil, errArtifactShape
	}

	return map[string][]byte{"envelope.json": envelope}, nil
}

func (c Collector) normalizeArtifact(ctx context.Context, data []byte, name string, latest ActionsRun, compared map[string]bool) (operation.Envelope, error) {
	decoded, decodeErr := operation.Decode(data)
	if decodeErr != nil {
		return operation.Envelope{}, fmt.Errorf("%w: malformed envelope JSON: %w", ErrArtifactBinding, decodeErr)
	}

	if name != EnvelopeArtifactPrefix+decoded.EventID {
		return operation.Envelope{}, fmt.Errorf("%w: artifact name does not match event_id", ErrArtifactBinding)
	}

	if decoded.IsRecovered() {
		return c.normalizeRecoveredArtifact(ctx, decoded, latest, compared)
	}

	if err := checkProducingRun(decoded, latest); err != nil {
		return operation.Envelope{}, err
	}

	attempt := runEnvelopeAttempt(decoded)
	if attempt < 1 || attempt > latest.Attempt {
		return operation.Envelope{}, fmt.Errorf("%w: envelope attempt %d is outside 1..%d", ErrArtifactBinding, attempt, latest.Attempt)
	}

	verified := latest
	if latest.Workflow == operation.AutomaticEffectWorkflow {
		attemptRun, err := c.verifiedRecordedAttempt(ctx, latest, *decoded.Run, compared)
		if err != nil {
			return operation.Envelope{}, err
		}

		verified = attemptRun
	} else if attempt != latest.Attempt {
		attemptRun, err := c.API.workflowRun(ctx, latest.ID, attempt)
		if err != nil {
			return operation.Envelope{}, err
		}

		verified = attemptRun

		if err := c.API.verifyRunCached(ctx, verified, compared); err != nil {
			return operation.Envelope{}, err
		}
	}

	bindingRun := verified
	if decoded.Staging != nil {
		// GitHub reuses the original workflow actor's authority for a
		// job-only rerun. Preserve it for the binding and retain the
		// current triggering actor for the public audit.
		if verified.Actor == "" || verified.ActorID <= 0 {
			return operation.Envelope{}, fmt.Errorf("%w: staging lacks the original workflow actor", ErrArtifactBinding)
		}

		bindingRun.TriggeringActor, bindingRun.TriggeringActorID = verified.Actor, verified.ActorID
	}

	expected, err := expectedForEnvelopeRun(bindingRun, decoded.Kind)
	if err != nil {
		return operation.Envelope{}, err
	}

	expectedActor := auditActorForRun(verified)
	if decoded.Actor != "" && decoded.Actor != expectedActor {
		return operation.Envelope{}, fmt.Errorf("%w: actor does not match its API binding", ErrArtifactBinding)
	}

	if decoded.Status.Terminal() {
		normalized, err := operation.Normalize(data, expected)
		if err != nil {
			return operation.Envelope{}, fmt.Errorf("%w: %w", ErrArtifactBinding, err)
		}

		normalized.Actor = expectedActor

		return normalized, nil
	}

	if decoded.OperationID != expected.OperationID || decoded.Kind != expected.Kind || decoded.Subject != expected.Subject ||
		decoded.Lineage != expected.Lineage || decoded.RequestID != expected.RequestID ||
		!sameOptionalRun(decoded.RecordedBy, expected.RecordedBy) ||
		(expected.IntentDigest != "" && (decoded.Intent == nil || decoded.Intent.Digest() != expected.IntentDigest)) {
		return operation.Envelope{}, fmt.Errorf("%w: non-terminal operation binding", ErrArtifactBinding)
	}

	if decoded.Kind == operation.KindRepair && (decoded.RepairIteration < expected.RepairIteration || decoded.RepairIteration > operation.MaxRepairIterations) {
		return operation.Envelope{}, fmt.Errorf("%w: repair iteration", ErrArtifactBinding)
	}

	decoded.Actor = expectedActor

	return decoded, nil
}

func checkProducingRun(event operation.Envelope, run ActionsRun) error {
	if _, err := expectedRunWorkflow(event.Kind, run.Workflow); err != nil && (run.Workflow != "decision.yml" || event.Kind != operation.KindApply) {
		return err
	}

	if event.Kind == operation.KindSweep {
		if event.RecordedBy == nil || event.RecordedBy.Repository != run.Repository || event.RecordedBy.Workflow != run.Workflow || event.RecordedBy.ID != run.ID {
			return fmt.Errorf("%w: sweep recorded_by must be the artifact run", ErrArtifactBinding)
		}

		return nil
	}

	if event.Run == nil || event.Run.Repository != run.Repository || event.Run.Workflow != run.Workflow || event.Run.ID != run.ID {
		return fmt.Errorf("%w: envelope run is not the producing artifact run", ErrArtifactBinding)
	}

	if event.RecordedBy != nil && (event.RecordedBy.Repository != run.Repository || event.RecordedBy.Workflow != run.Workflow || event.RecordedBy.ID != run.ID || event.RecordedBy.Attempt != event.Run.Attempt) {
		return fmt.Errorf("%w: recorded_by is not the producing artifact attempt", ErrArtifactBinding)
	}

	return nil
}
