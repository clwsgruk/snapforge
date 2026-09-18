package artifact

import (
	"bytes"
	"cmp"
	"context"
	"errors"
	"fmt"
	"slices"
	"testing"
	"time"
)

var (
	errNotFound            = errors.New("not found")
	errSharedMetadataOwner = errors.New("single-owner metadata received shared reference")
)

// singleOwnerMetadata models one owner per content reference. Shared-owner
// retention belongs to the real state integration tests; this double rejects it.
type singleOwnerMetadata struct{ records map[string]Record }

func (m *singleOwnerMetadata) RecordArtifact(_ context.Context, record Record) error {
	if m.records == nil {
		m.records = map[string]Record{}
	}

	if previous, ok := m.records[record.Reference]; ok {
		if previous.ExecutionID != record.ExecutionID || previous.Kind != record.Kind {
			return fmt.Errorf("%w: %s", errSharedMetadataOwner, record.Reference)
		}

		previous.Pinned = previous.Pinned || record.Pinned
		if previous.ExpiresAt.IsZero() || record.ExpiresAt.IsZero() {
			previous.ExpiresAt = time.Time{}
		} else if record.ExpiresAt.After(previous.ExpiresAt) {
			previous.ExpiresAt = record.ExpiresAt
		}

		record = previous
	}

	m.records[record.Reference] = record

	return nil
}

func (m *singleOwnerMetadata) Artifact(_ context.Context, reference string) (Record, error) {
	record, ok := m.records[reference]
	if !ok {
		return Record{}, errNotFound
	}

	return record, nil
}

func (m *singleOwnerMetadata) ArtifactUsage(_ context.Context) (int64, error) {
	var result int64
	for _, record := range m.records {
		result += record.Size
	}

	return result, nil
}

func (m *singleOwnerMetadata) ExpiredArtifacts(_ context.Context, before time.Time, limit int) ([]Record, error) {
	result := []Record{}

	for _, record := range m.records {
		if !record.Pinned && !record.ExpiresAt.IsZero() && !record.ExpiresAt.After(before) {
			result = append(result, record)
		}
	}

	slices.SortFunc(result, func(a, b Record) int {
		if order := a.ExpiresAt.Compare(b.ExpiresAt); order != 0 {
			return order
		}

		return a.CreatedAt.Compare(b.CreatedAt)
	})

	return limitedRecords(result, limit), nil
}

func (m *singleOwnerMetadata) OldestUnpinnedArtifacts(_ context.Context, limit int) ([]Record, error) {
	result := []Record{}

	for _, record := range m.records {
		if !record.Pinned {
			result = append(result, record)
		}
	}

	slices.SortFunc(result, func(a, b Record) int {
		return cmp.Compare(a.CreatedAt.UnixNano(), b.CreatedAt.UnixNano())
	})

	return limitedRecords(result, limit), nil
}

func (m *singleOwnerMetadata) DeleteArtifact(_ context.Context, reference string) error {
	delete(m.records, reference)

	return nil
}

func (m *singleOwnerMetadata) SetExecutionArtifactRetention(_ context.Context, executionID string, pinned bool, expiresAt time.Time) error {
	for reference, record := range m.records {
		if record.ExecutionID == executionID {
			record.Pinned, record.ExpiresAt = pinned, expiresAt
			m.records[reference] = record
		}
	}

	return nil
}

func TestPutDeduplicatesByContent(t *testing.T) {
	t.Parallel()

	metadata := &singleOwnerMetadata{}

	store, err := New(t.TempDir(), metadata, 1024)
	if err != nil {
		t.Fatalf("New() failed: %v", err)
	}

	input := Record{ExecutionID: "execution-1", Repository: "snapcrafters/example", Kind: "log"}

	first, err := store.Put(t.Context(), input, bytes.NewBufferString("same"), 100)
	if err != nil {
		t.Fatalf("first Put() failed: %v", err)
	}

	second, err := store.Put(t.Context(), input, bytes.NewBufferString("same"), 100)
	if err != nil {
		t.Fatalf("second Put() failed: %v", err)
	}

	if first.Reference != second.Reference {
		t.Fatalf("Put() references = %q and %q, want equal", first.Reference, second.Reference)
	}
}

func limitedRecords(records []Record, limit int) []Record {
	if limit >= 0 && len(records) > limit {
		return records[:limit]
	}

	return records
}
