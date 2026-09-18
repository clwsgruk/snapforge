package artifact_test

import (
	"context"
	"errors"
	"os"
	"path/filepath"
	"strings"
	"testing"
	"time"

	"github.com/clwsgruk/snapforge/internal/artifact"
)

// Other metadata methods deliberately have no implementation: sampling must
// only read usage, without publication, retention or collection calls.
type capacityMetadata struct {
	artifact.Metadata
	usage   int64
	err     error
	reads   int
	context context.Context
}

func (m *capacityMetadata) ArtifactUsage(ctx context.Context) (int64, error) {
	m.reads++
	m.context = ctx

	return m.usage, m.err
}

func TestCapacityStatusLogicalThresholdsAndConfiguredCapacity(t *testing.T) {
	for _, test := range []struct {
		name         string
		capacity     int64
		usage        int64
		wantCapacity int64
		wantCleanup  int64
		wantTarget   int64
		wantAbove    bool
	}{
		{name: "empty", capacity: 100, wantCapacity: 100, wantCleanup: 90, wantTarget: 80},
		{name: "below target", capacity: 100, usage: 79, wantCapacity: 100, wantCleanup: 90, wantTarget: 80},
		{name: "at target", capacity: 100, usage: 80, wantCapacity: 100, wantCleanup: 90, wantTarget: 80},
		{name: "below cleanup", capacity: 100, usage: 89, wantCapacity: 100, wantCleanup: 90, wantTarget: 80},
		{name: "at cleanup", capacity: 100, usage: 90, wantCapacity: 100, wantCleanup: 90, wantTarget: 80},
		{name: "above cleanup", capacity: 100, usage: 91, wantCapacity: 100, wantCleanup: 90, wantTarget: 80, wantAbove: true},
		{name: "fractional ratios truncate", capacity: 99, usage: 90, wantCapacity: 99, wantCleanup: 89, wantTarget: 79, wantAbove: true},
		{name: "one byte capacity", capacity: 1, usage: 1, wantCapacity: 1, wantAbove: true},
		{name: "zero selects default", wantCapacity: artifact.DefaultCapacity, wantCleanup: 9663676416, wantTarget: 8589934592},
		{name: "negative selects default", capacity: -1, wantCapacity: artifact.DefaultCapacity, wantCleanup: 9663676416, wantTarget: 8589934592},
	} {
		t.Run(test.name, func(t *testing.T) {
			metadata := &capacityMetadata{usage: test.usage}

			store, err := artifact.New(t.TempDir(), metadata, test.capacity)
			if err != nil {
				t.Fatalf("create artifact store: %v", err)
			}

			before := time.Now()
			got, err := store.CapacityStatus(t.Context())
			after := time.Now()

			if err != nil {
				t.Fatalf("sample capacity: %v", err)
			}

			if got.SampledAt.Before(before) || got.SampledAt.After(after) || got.SampledAt.Location() != time.UTC {
				t.Errorf("sample time = %v, want UTC time between %v and %v", got.SampledAt, before, after)
			}

			got.SampledAt = time.Time{}

			want := artifact.CapacityStatus{LogicalMetadataBytes: test.usage, ConfiguredCapacityBytes: test.wantCapacity, CleanupThresholdBytes: test.wantCleanup, CollectionTargetBytes: test.wantTarget, AboveCleanupThreshold: test.wantAbove}
			if got != want {
				t.Errorf("capacity = %+v, want %+v", got, want)
			}

			if metadata.reads != 1 || metadata.context != t.Context() {
				t.Errorf("metadata reads = %d, context = %v; want one read with caller context", metadata.reads, metadata.context)
			}
		})
	}
}

func TestCapacityStatusPreservesMetadataError(t *testing.T) {
	cause := errInjectedMetadata
	metadata := &capacityMetadata{usage: 100, err: cause}

	store, err := artifact.New(t.TempDir(), metadata, 100)
	if err != nil {
		t.Fatalf("create store: %v", err)
	}

	got, err := store.CapacityStatus(t.Context())
	if !errors.Is(err, cause) || got != (artifact.CapacityStatus{}) {
		t.Errorf("sample = %+v, %v; want empty status and metadata cause", got, err)
	}

	if metadata.reads != 1 {
		t.Errorf("metadata reads = %d, want one", metadata.reads)
	}
}

func TestCapacityStatusDoesNotTouchArtifactFilesystem(t *testing.T) {
	root := t.TempDir()
	metadata := &capacityMetadata{usage: 91}

	store, err := artifact.New(root, metadata, 100)
	if err != nil {
		t.Fatalf("create store: %v", err)
	}
	// Removing the initialized directory proves sampling does not require a
	// filesystem operation or create the otherwise absent lifecycle lock.
	if err := os.RemoveAll(root); err != nil {
		t.Fatalf("remove fixture artifact root: %v", err)
	}

	status, err := store.CapacityStatus(t.Context())
	if err != nil || status.LogicalMetadataBytes != 91 || !status.AboveCleanupThreshold {
		t.Fatalf("sample without artifact root = %+v, %v", status, err)
	}

	if _, err := os.Stat(root); !errors.Is(err, os.ErrNotExist) {
		t.Errorf("root stat = %v, want absent root preserved", err)
	}

	if _, err := os.Stat(filepath.Join(root, ".lifecycle.lock")); !errors.Is(err, os.ErrNotExist) {
		t.Errorf("lock stat = %v, want absent lock preserved", err)
	}
}

func TestCapacityStatusCountsSharedRecordedContentOnce(t *testing.T) {
	metadata := recoveryMetadata(t)

	store, err := artifact.New(t.TempDir(), metadata, 100)
	if err != nil {
		t.Fatalf("create store: %v", err)
	}

	const content = "shared bytes"
	for _, execution := range []string{"first", "second"} {
		if _, err := store.Put(t.Context(), artifact.Record{ExecutionID: execution, Repository: "example/repo", Kind: "log", Pinned: true}, strings.NewReader(content), 100); err != nil {
			t.Fatalf("publish for %s: %v", execution, err)
		}
	}

	status, err := store.CapacityStatus(t.Context())
	if err != nil || status.LogicalMetadataBytes != int64(len(content)) {
		t.Errorf("shared usage = %+v, %v; want %d logical bytes", status, err, len(content))
	}

	if err := store.RetainExecution(t.Context(), "first", false, time.Now().Add(-time.Hour)); err != nil {
		t.Fatalf("release first owner: %v", err)
	}

	if removed, err := store.Collect(t.Context()); removed != 0 || err != nil {
		t.Errorf("collect shared content = %d, %v; second owner must retain it", removed, err)
	}
}

func TestCapacityStatusPassesCancellationToRealMetadata(t *testing.T) {
	metadata := recoveryMetadata(t)

	store, err := artifact.New(t.TempDir(), metadata, 100)
	if err != nil {
		t.Fatalf("create store: %v", err)
	}

	ctx, cancel := context.WithCancel(t.Context())
	cancel()

	got, err := store.CapacityStatus(ctx)
	if !errors.Is(err, context.Canceled) || got != (artifact.CapacityStatus{}) {
		t.Errorf("canceled sample = %+v, %v; want empty status and context cancellation", got, err)
	}
}
