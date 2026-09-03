package state

import (
	"context"
	"errors"
	"os"
	"testing"

	"github.com/clwsgruk/snapcrafters-monitor/internal/features/dashboard"
	"github.com/clwsgruk/snapcrafters-monitor/internal/snapshot"
)

func TestSaveAndLoadLatestSnapshot(t *testing.T) {
	store, err := New(t.TempDir())
	if err != nil {
		t.Fatal(err)
	}
	first := snapshot.EmptySnapshot()
	first.CollectedAt = "2026-09-01T00:00:00Z"
	second := snapshot.EmptySnapshot()
	second.CollectedAt = "2026-09-02T00:00:00Z"
	for _, snapshot := range []snapshot.Snapshot{first, second} {
		if _, err := store.SaveSnapshot(context.Background(), snapshot); err != nil {
			t.Fatal(err)
		}
	}
	latest, err := store.LatestSnapshot(context.Background())
	if err != nil {
		t.Fatal(err)
	}
	if latest.CollectedAt != second.CollectedAt {
		t.Fatalf("latest=%s", latest.CollectedAt)
	}
}

func TestSaveSameCollectedAtDoesNotOverwrite(t *testing.T) {
	root := t.TempDir()
	store, err := New(root)
	if err != nil {
		t.Fatal(err)
	}
	snapshot := snapshot.EmptySnapshot()
	snapshot.CollectedAt = "2026-09-01T00:00:00Z"
	first, err := store.SaveSnapshot(context.Background(), snapshot)
	if err != nil {
		t.Fatal(err)
	}
	second, err := store.SaveSnapshot(context.Background(), snapshot)
	if err != nil {
		t.Fatal(err)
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
		t.Fatal(err)
	}
	_, err = store.LatestSnapshot(context.Background())
	if !errors.Is(err, dashboard.ErrNoSnapshot) {
		t.Fatalf("err=%v", err)
	}
}
