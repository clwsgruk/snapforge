package artifact

import (
	"bytes"
	"context"
	"errors"
	"testing"
	"time"
)

var errNotFound = errors.New("not found")

type memoryMetadata struct{ records map[string]Record }

func (m *memoryMetadata) RecordArtifact(_ context.Context, record Record) error {
	if m.records == nil {
		m.records = map[string]Record{}
	}

	m.records[record.Reference] = record

	return nil
}

func (m *memoryMetadata) Artifact(_ context.Context, reference string) (Record, error) {
	record, ok := m.records[reference]
	if !ok {
		return Record{}, errNotFound
	}

	return record, nil
}

func (m *memoryMetadata) ArtifactUsage(_ context.Context) (int64, error) {
	var result int64
	for _, record := range m.records {
		result += record.Size
	}

	return result, nil
}

func (m *memoryMetadata) ExpiredArtifacts(_ context.Context, before time.Time, _ int) ([]Record, error) {
	result := []Record{}

	for _, record := range m.records {
		if !record.Pinned && !record.ExpiresAt.IsZero() && !record.ExpiresAt.After(before) {
			result = append(result, record)
		}
	}

	return result, nil
}

func (m *memoryMetadata) OldestUnpinnedArtifacts(_ context.Context, _ int) ([]Record, error) {
	result := []Record{}

	for _, record := range m.records {
		if !record.Pinned {
			result = append(result, record)
		}
	}

	return result, nil
}

func (m *memoryMetadata) DeleteArtifact(_ context.Context, reference string) error {
	delete(m.records, reference)

	return nil
}

func (m *memoryMetadata) SetExecutionArtifactRetention(_ context.Context, executionID string, pinned bool, expiresAt time.Time) error {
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

	metadata := &memoryMetadata{}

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
