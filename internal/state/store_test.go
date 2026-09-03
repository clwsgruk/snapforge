package state

import (
	"errors"
	"os"
	"testing"

	"github.com/clwsgruk/snapcrafters-monitor/internal/features/dashboard"
	"github.com/clwsgruk/snapcrafters-monitor/internal/snapshot"
)

func TestSaveAndLoadLatestSnapshot(t *testing.T) {
	store, err := New(t.TempDir())
	if err != nil {
		t.Fatalf("New() failed: %v", err)
	}
	first := snapshot.EmptySnapshot()
	first.CollectedAt = "2026-09-01T00:00:00Z"
	second := snapshot.EmptySnapshot()
	second.CollectedAt = "2026-09-02T00:00:00Z"
	for _, snapshot := range []snapshot.Snapshot{first, second} {
		if _, err := store.SaveSnapshot(t.Context(), snapshot); err != nil {
			t.Fatalf("SaveSnapshot() failed: %v", err)
		}
	}
	latest, err := store.LatestSnapshot(t.Context())
	if err != nil {
		t.Fatalf("LatestSnapshot() failed: %v", err)
	}
	if latest.CollectedAt != second.CollectedAt {
		t.Fatalf("latest=%s", latest.CollectedAt)
	}
}

func TestSaveSameCollectedAtDoesNotOverwrite(t *testing.T) {
	root := t.TempDir()
	store, err := New(root)
	if err != nil {
		t.Fatalf("New() failed: %v", err)
	}
	snapshot := snapshot.EmptySnapshot()
	snapshot.CollectedAt = "2026-09-01T00:00:00Z"
	first, err := store.SaveSnapshot(t.Context(), snapshot)
	if err != nil {
		t.Fatalf("first SaveSnapshot() failed: %v", err)
	}
	second, err := store.SaveSnapshot(t.Context(), snapshot)
	if err != nil {
		t.Fatalf("second SaveSnapshot() failed: %v", err)
	}
	if first == second {
		t.Fatalf("same-second snapshots collided: %s", first)
	}
	entries, err := os.ReadDir(root + "/snapshots")
	if err != nil || len(entries) != 2 {
		t.Fatalf("entries=%d err=%v", len(entries), err)
	}
}
func TestEmptyStore(t *testing.T) {
	store, err := New(t.TempDir())
	if err != nil {
		t.Fatalf("New() failed: %v", err)
	}
	_, err = store.LatestSnapshot(t.Context())
	if !errors.Is(err, dashboard.ErrNoSnapshot) {
		t.Fatalf("err=%v", err)
	}
}
