package artifact

import (
	"context"
	"fmt"
	"path/filepath"
	"slices"
	"testing"
	"time"
)

type observedCandidateMetadata struct {
	singleOwnerMetadata
	expiredLimits []int
	quotaLimits   []int
}

func (m *observedCandidateMetadata) ExpiredArtifacts(ctx context.Context, before time.Time, limit int) ([]Record, error) {
	m.expiredLimits = append(m.expiredLimits, limit)

	return m.singleOwnerMetadata.ExpiredArtifacts(ctx, before, limit)
}

func (m *observedCandidateMetadata) OldestUnpinnedArtifacts(ctx context.Context, limit int) ([]Record, error) {
	m.quotaLimits = append(m.quotaLimits, limit)

	return m.singleOwnerMetadata.OldestUnpinnedArtifacts(ctx, limit)
}

func TestCollectBoundsEachCandidateBatchAndMakesProgressOnRetry(t *testing.T) {
	for _, test := range []struct {
		name              string
		capacity          int64
		expired           bool
		wantSecondRemoved int
		wantRemaining     int
		wantQuotaLimits   []int
	}{
		{name: "expired batch exhaustion", capacity: 10000, expired: true, wantSecondRemoved: 100},
		{name: "quota batch exhaustion above cleanup threshold", capacity: 100, wantSecondRemoved: 20, wantRemaining: 80, wantQuotaLimits: []int{1000, 1000}},
	} {
		t.Run(test.name, func(t *testing.T) {
			root := t.TempDir()
			metadata := &observedCandidateMetadata{singleOwnerMetadata: singleOwnerMetadata{records: map[string]Record{}}}

			store, err := New(root, metadata, test.capacity)
			if err != nil {
				t.Fatalf("create store: %v", err)
			}

			base := time.Date(2026, time.January, 1, 0, 0, 0, 0, time.UTC)
			// Missing blobs are intentional: deletion must reconcile already-unlinked
			// metadata without requiring thousands of redundant file fixtures.
			for i := range 1100 {
				reference := fmt.Sprintf("candidate-%04d", i)

				record := Record{Reference: reference, Path: filepath.Join(root, reference), Size: 1, CreatedAt: base.Add(time.Duration(i) * time.Second)}
				if test.expired {
					record.ExpiresAt = base.Add(time.Duration(i) * time.Second)
				}

				metadata.records[reference] = record
			}

			removed, err := store.Collect(t.Context())
			if removed != 1000 || err != nil {
				t.Fatalf("first batch = %d, %v; want 1000 completed deletions", removed, err)
			}

			if len(metadata.records) != 100 {
				t.Fatalf("remaining records = %d, want 100", len(metadata.records))
			}

			if _, present := metadata.records["candidate-1000"]; !present {
				t.Error("first batch removed a newer candidate beyond its bound")
			}

			if !test.expired {
				usage, err := metadata.ArtifactUsage(t.Context())
				if err != nil || usage <= int64(float64(test.capacity)*DefaultCleanupRatio) {
					t.Fatalf("usage after successful bounded collection = %d, %v; want above cleanup threshold", usage, err)
				}
			}

			removed, err = store.Collect(t.Context())
			if removed != test.wantSecondRemoved || err != nil {
				t.Errorf("second batch = %d, %v; want %d deletions", removed, err, test.wantSecondRemoved)
			}

			if len(metadata.records) != test.wantRemaining {
				t.Errorf("remaining = %d, want %d", len(metadata.records), test.wantRemaining)
			}

			if !slices.Equal(metadata.expiredLimits, []int{1000, 1000}) || !slices.Equal(metadata.quotaLimits, test.wantQuotaLimits) {
				t.Errorf("query bounds: expired %v, quota %v; want expired [1000 1000], quota %v", metadata.expiredLimits, metadata.quotaLimits, test.wantQuotaLimits)
			}
		})
	}
}
