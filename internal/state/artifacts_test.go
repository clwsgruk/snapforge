package state

import (
	"strings"
	"testing"
	"time"

	"github.com/clwsgruk/snapforge/internal/artifact"
)

func TestSharedArtifactSurvivesAnotherExecutionsRelease(t *testing.T) {
	store, err := New(t.TempDir())
	if err != nil {
		t.Fatalf("open artifact metadata: %v", err)
	}

	t.Cleanup(func() {
		closeErr := store.Close()
		if closeErr != nil {
			t.Errorf("close artifact metadata: %v", closeErr)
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

	retainExecutionErr := blobs.RetainExecution(t.Context(), "proposal-a", false, past)
	if retainExecutionErr != nil {
		t.Fatalf("release proposal A: %v", retainExecutionErr)
	}

	_, collectErr := blobs.Collect(t.Context())
	if collectErr != nil {
		t.Fatalf("collect after releasing A: %v", collectErr)
	}

	file, record, err := blobs.Open(t.Context(), reference)
	if err != nil {
		t.Fatalf("B's pinned artifact disappeared: %v", err)
	}

	closeErr2 := file.Close()
	if closeErr2 != nil {
		t.Fatalf("close shared artifact: %v", closeErr2)
	}

	if !record.Pinned {
		t.Fatal("B's artifact was unpinned by A's release")
	}

	future := time.Now().UTC().Add(time.Hour)

	retainExecutionErr2 := blobs.RetainExecution(t.Context(), "proposal-b", false, future)
	if retainExecutionErr2 != nil {
		t.Fatalf("release proposal B: %v", retainExecutionErr2)
	}

	record, err = store.Artifact(t.Context(), reference)
	if err != nil || record.Pinned || !record.ExpiresAt.Equal(future) {
		t.Fatalf("shared retention=%+v err=%v, want latest expiry %v", record, err, future)
	}

	retainExecutionErr3 := blobs.RetainExecution(t.Context(), "proposal-b", false, past)
	if retainExecutionErr3 != nil {
		t.Fatalf("expire proposal B: %v", retainExecutionErr3)
	}

	_, collectErr2 := blobs.Collect(t.Context())
	if collectErr2 != nil {
		t.Fatalf("collect after both releases: %v", collectErr2)
	}

	_, artifactErr := store.Artifact(t.Context(), reference)
	if artifactErr == nil {
		t.Fatal("expired unpinned shared blob remains after collection")
	}
}

func retentionRecord(t *testing.T, store *Store, execution, kind string, pinned bool, expires time.Time) string {
	t.Helper()

	const reference = "artifact://sha256/shared"

	recordArtifactErr := store.RecordArtifact(t.Context(), artifact.Record{
		Reference: reference, SHA256: "shared", ExecutionID: execution, Repository: "snapcrafters/example", Kind: kind,
		Path: "/unused-test-metadata", CreatedAt: time.Now().UTC(), Pinned: pinned, ExpiresAt: expires,
	})
	if recordArtifactErr != nil {
		t.Fatalf("record %s/%s retention: %v", execution, kind, recordArtifactErr)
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
		closeErr := store.Close()
		if closeErr != nil {
			t.Errorf("close retention metadata: %v", closeErr)
		}
	})
	reference := retentionRecord(t, store, "a", "patch", true, time.Time{})
	retentionRecord(t, store, "b", "patch", true, time.Time{})
	// Model the prior schema: links and aggregate protection exist, individual
	// retention rows do not. Opening the new schema must conservatively bootstrap.
	_, execContextErr := store.db.ExecContext(t.Context(), "DROP TABLE artifact_retention")
	if execContextErr != nil {
		t.Fatalf("prepare prior retention schema: %v", execContextErr)
	}

	reopen := func() {
		closeErr2 := store.Close()
		if closeErr2 != nil {
			t.Fatalf("close before reopening: %v", closeErr2)
		}

		store, err = New(root)
		if err != nil {
			t.Fatalf("reopen retention metadata: %v", err)
		}
	}
	reopen()

	past := time.Now().UTC().Add(-time.Hour)

	setExecutionArtifactRetentionErr := store.SetExecutionArtifactRetention(t.Context(), "a", false, past)
	if setExecutionArtifactRetentionErr != nil {
		t.Fatalf("release bootstrapped A: %v", setExecutionArtifactRetentionErr)
	}

	reopen()

	var aPinned int

	scanErr := store.db.QueryRowContext(t.Context(), "SELECT pinned FROM artifact_retention WHERE execution_id='a'").Scan(&aPinned)
	if scanErr != nil {
		t.Fatalf("read released owner: %v", scanErr)
	}

	if aPinned != 0 {
		t.Fatal("reopening restored A's released pin from B's aggregate pin")
	}

	record, err := store.Artifact(t.Context(), reference)
	if err != nil || !record.Pinned {
		t.Fatalf("B lost bootstrap protection: record=%+v err=%v", record, err)
	}

	setExecutionArtifactRetentionErr2 := store.SetExecutionArtifactRetention(t.Context(), "b", false, past)
	if setExecutionArtifactRetentionErr2 != nil {
		t.Fatalf("release bootstrapped B: %v", setExecutionArtifactRetentionErr2)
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
		closeErr := store.Close()
		if closeErr != nil {
			t.Errorf("close retention metadata: %v", closeErr)
		}
	})

	past, future := time.Now().UTC().Add(-time.Hour), time.Now().UTC().Add(time.Hour)
	reference := retentionRecord(t, store, "a", "patch", true, time.Time{})
	retentionRecord(t, store, "a", "validation", true, time.Time{})
	retentionRecord(t, store, "b", "log", false, time.Time{})

	setExecutionArtifactRetentionErr := store.SetExecutionArtifactRetention(t.Context(), "a", false, past)
	if setExecutionArtifactRetentionErr != nil {
		t.Fatalf("release all A kinds: %v", setExecutionArtifactRetentionErr)
	}

	record, err := store.Artifact(t.Context(), reference)
	if err != nil || record.Pinned || !record.ExpiresAt.IsZero() {
		t.Fatalf("indefinite B retention=%+v err=%v", record, err)
	}

	expired, err := store.ExpiredArtifacts(t.Context(), future, 100)
	if err != nil || len(expired) != 0 {
		t.Fatalf("indefinite artifact selected for expiry: %v err=%v", expired, err)
	}

	setExecutionArtifactRetentionErr2 := store.SetExecutionArtifactRetention(t.Context(), "b", false, future)
	if setExecutionArtifactRetentionErr2 != nil {
		t.Fatalf("bound B retention: %v", setExecutionArtifactRetentionErr2)
	}

	record, err = store.Artifact(t.Context(), reference)
	if err != nil || record.Pinned || !record.ExpiresAt.Equal(future) {
		t.Fatalf("finite aggregate retention=%+v err=%v", record, err)
	}

	setExecutionArtifactRetentionErr3 := store.SetExecutionArtifactRetention(t.Context(), "missing", true, time.Time{})
	if setExecutionArtifactRetentionErr3 == nil {
		t.Fatal("pinning nonexistent artifacts claimed success")
	}
}
