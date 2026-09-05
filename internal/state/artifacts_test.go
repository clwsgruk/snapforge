package state

import (
	"strings"
	"testing"
	"time"

	"github.com/clwsgruk/snapcrafters-monitor/internal/artifact"
)

func TestSharedArtifactSurvivesAnotherExecutionsRelease(t *testing.T) {
	store, err := New(t.TempDir())
	if err != nil {
		t.Fatalf("open artifact metadata: %v", err)
	}
	t.Cleanup(func() {
		if err := store.Close(); err != nil {
			t.Errorf("close artifact metadata: %v", err)
		}
	})
	blobs, err := artifact.New(t.TempDir(), store, 1024)
	if err != nil {
		t.Fatalf("open blob store: %v", err)
	}
	var reference string
	for _, execution := range []string{"proposal-a", "proposal-b"} {
		record, err := blobs.Put(t.Context(), artifact.Record{
			ExecutionID: execution, Repository: "snapcrafters/example", Kind: "patch", Pinned: true,
		}, strings.NewReader("identical validated content"), 1024)
		if err != nil {
			t.Fatalf("store shared artifact for %s: %v", execution, err)
		}
		reference = record.Reference
	}
	past := time.Now().UTC().Add(-time.Hour)
	if err := blobs.RetainExecution(t.Context(), "proposal-a", false, past); err != nil {
		t.Fatalf("release proposal A: %v", err)
	}
	if _, err := blobs.Collect(t.Context()); err != nil {
		t.Fatalf("collect after releasing A: %v", err)
	}
	file, record, err := blobs.Open(t.Context(), reference)
	if err != nil {
		t.Fatalf("B's pinned artifact disappeared: %v", err)
	}
	if err := file.Close(); err != nil {
		t.Fatalf("close shared artifact: %v", err)
	}
	if !record.Pinned {
		t.Fatal("B's artifact was unpinned by A's release")
	}
	future := time.Now().UTC().Add(time.Hour)
	if err := blobs.RetainExecution(t.Context(), "proposal-b", false, future); err != nil {
		t.Fatalf("release proposal B: %v", err)
	}
	record, err = store.Artifact(t.Context(), reference)
	if err != nil || record.Pinned || !record.ExpiresAt.Equal(future) {
		t.Fatalf("shared retention=%+v err=%v, want latest expiry %v", record, err, future)
	}
	if err := blobs.RetainExecution(t.Context(), "proposal-b", false, past); err != nil {
		t.Fatalf("expire proposal B: %v", err)
	}
	if _, err := blobs.Collect(t.Context()); err != nil {
		t.Fatalf("collect after both releases: %v", err)
	}
	if _, err := store.Artifact(t.Context(), reference); err == nil {
		t.Fatal("expired unpinned shared blob remains after collection")
	}
}

func retentionRecord(t *testing.T, store *Store, execution, kind string, pinned bool, expires time.Time) string {
	t.Helper()
	const reference = "artifact://sha256/shared"
	if err := store.RecordArtifact(t.Context(), artifact.Record{
		Reference: reference, SHA256: "shared", ExecutionID: execution, Repository: "snapcrafters/example", Kind: kind,
		Path: "/unused-test-metadata", CreatedAt: time.Now().UTC(), Pinned: pinned, ExpiresAt: expires,
	}); err != nil {
		t.Fatalf("record %s/%s retention: %v", execution, kind, err)
	}
	return reference
}

func TestArtifactRetentionBootstrapAndReopenPreserveEachOwner(t *testing.T) {
	root := t.TempDir()
	store, err := New(root)
	if err != nil {
		t.Fatalf("open retention metadata: %v", err)
	}
	t.Cleanup(func() {
		if err := store.Close(); err != nil {
			t.Errorf("close retention metadata: %v", err)
		}
	})
	reference := retentionRecord(t, store, "a", "patch", true, time.Time{})
	retentionRecord(t, store, "b", "patch", true, time.Time{})
	// Model the prior schema: links and aggregate protection exist, individual
	// retention rows do not. Opening the new schema must conservatively bootstrap.
	if _, err := store.db.ExecContext(t.Context(), "DROP TABLE artifact_retention"); err != nil {
		t.Fatalf("prepare prior retention schema: %v", err)
	}
	reopen := func() {
		if err := store.Close(); err != nil {
			t.Fatalf("close before reopening: %v", err)
		}
		store, err = New(root)
		if err != nil {
			t.Fatalf("reopen retention metadata: %v", err)
		}
	}
	reopen()
	past := time.Now().UTC().Add(-time.Hour)
	if err := store.SetExecutionArtifactRetention(t.Context(), "a", false, past); err != nil {
		t.Fatalf("release bootstrapped A: %v", err)
	}
	reopen()
	var aPinned int
	if err := store.db.QueryRowContext(t.Context(), "SELECT pinned FROM artifact_retention WHERE execution_id='a'").Scan(&aPinned); err != nil {
		t.Fatalf("read released owner: %v", err)
	}
	if aPinned != 0 {
		t.Fatal("reopening restored A's released pin from B's aggregate pin")
	}
	record, err := store.Artifact(t.Context(), reference)
	if err != nil || !record.Pinned {
		t.Fatalf("B lost bootstrap protection: record=%+v err=%v", record, err)
	}
	if err := store.SetExecutionArtifactRetention(t.Context(), "b", false, past); err != nil {
		t.Fatalf("release bootstrapped B: %v", err)
	}
	reopen()
	record, err = store.Artifact(t.Context(), reference)
	if err != nil || record.Pinned || !record.ExpiresAt.Equal(past) {
		t.Fatalf("released metadata after reopening=%+v err=%v", record, err)
	}
}

func TestArtifactRetentionIndefiniteAndMultipleKinds(t *testing.T) {
	store, err := New(t.TempDir())
	if err != nil {
		t.Fatalf("open retention metadata: %v", err)
	}
	t.Cleanup(func() {
		if err := store.Close(); err != nil {
			t.Errorf("close retention metadata: %v", err)
		}
	})
	past, future := time.Now().UTC().Add(-time.Hour), time.Now().UTC().Add(time.Hour)
	reference := retentionRecord(t, store, "a", "patch", true, time.Time{})
	retentionRecord(t, store, "a", "validation", true, time.Time{})
	retentionRecord(t, store, "b", "log", false, time.Time{})
	if err := store.SetExecutionArtifactRetention(t.Context(), "a", false, past); err != nil {
		t.Fatalf("release all A kinds: %v", err)
	}
	record, err := store.Artifact(t.Context(), reference)
	if err != nil || record.Pinned || !record.ExpiresAt.IsZero() {
		t.Fatalf("indefinite B retention=%+v err=%v", record, err)
	}
	expired, err := store.ExpiredArtifacts(t.Context(), future, 100)
	if err != nil || len(expired) != 0 {
		t.Fatalf("indefinite artifact selected for expiry: %v err=%v", expired, err)
	}
	if err := store.SetExecutionArtifactRetention(t.Context(), "b", false, future); err != nil {
		t.Fatalf("bound B retention: %v", err)
	}
	record, err = store.Artifact(t.Context(), reference)
	if err != nil || record.Pinned || !record.ExpiresAt.Equal(future) {
		t.Fatalf("finite aggregate retention=%+v err=%v", record, err)
	}
	if err := store.SetExecutionArtifactRetention(t.Context(), "missing", true, time.Time{}); err == nil {
		t.Fatal("pinning nonexistent artifacts claimed success")
	}
}
