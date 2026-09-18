package artifact

import (
	"bytes"
	"context"
	"errors"
	"os"
	"os/exec"
	"sync"
	"testing"
	"time"
)

type pausedCollectionMetadata struct {
	memoryMetadata
	selected chan struct{}
	resume   chan struct{}
	once     sync.Once
}

type pausedArtifactReader struct {
	reader  *bytes.Reader
	started chan struct{}
	resume  chan struct{}
	once    sync.Once
}

func (r *pausedArtifactReader) Read(buffer []byte) (int, error) {
	r.once.Do(func() { close(r.started); <-r.resume })

	return r.reader.Read(buffer)
}

func TestSlowArtifactCopyDoesNotBlockExistingViews(t *testing.T) {
	store, err := New(t.TempDir(), &memoryMetadata{}, 1024)
	if err != nil {
		t.Fatalf("create artifact store: %v", err)
	}

	input := Record{ExecutionID: "existing", Repository: "snapcrafters/example", Kind: "log", Pinned: true}

	record, err := store.Put(t.Context(), input, bytes.NewBufferString("existing"), 100)
	if err != nil {
		t.Fatalf("publish existing artifact: %v", err)
	}

	reader := &pausedArtifactReader{reader: bytes.NewReader([]byte("new")), started: make(chan struct{}), resume: make(chan struct{})}
	finished := make(chan error, 1)

	go func() { _, err := store.Put(t.Context(), input, reader, 100); finished <- err }()

	<-reader.started

	defer func() {
		select {
		case <-reader.resume:
		default:
			close(reader.resume)
		}
	}()

	ctx, cancel := context.WithTimeout(t.Context(), 100*time.Millisecond)
	defer cancel()

	file, _, err := store.Open(ctx, record.Reference)
	if err != nil {
		t.Fatalf("pending temporary copy blocked artifact view: %v", err)
	}

	closeErr := file.Close()
	if closeErr != nil {
		t.Fatalf("close existing artifact: %v", closeErr)
	}

	close(reader.resume)

	operationErr := <-finished
	if operationErr != nil {
		t.Fatalf("finish artifact publication: %v", operationErr)
	}
}

func (m *pausedCollectionMetadata) ExpiredArtifacts(ctx context.Context, before time.Time, limit int) ([]Record, error) {
	records, err := m.memoryMetadata.ExpiredArtifacts(ctx, before, limit)
	m.once.Do(func() { close(m.selected); <-m.resume })

	return records, err
}

func TestCollectionAndSameRootPublicationAreSerialized(t *testing.T) {
	metadata := &pausedCollectionMetadata{selected: make(chan struct{}), resume: make(chan struct{})}
	root := t.TempDir()

	collector, err := New(root, metadata, 1024)
	if err != nil {
		t.Fatalf("create collector: %v", err)
	}

	publisher, err := New(root, metadata, 1024)
	if err != nil {
		t.Fatalf("create same-root publisher: %v", err)
	}

	input := Record{ExecutionID: "old", Repository: "snapcrafters/example", Kind: "patch", ExpiresAt: time.Now().UTC().Add(-time.Hour)}

	_, putErr := publisher.Put(t.Context(), input, bytes.NewBufferString("same"), 100)
	if putErr != nil {
		t.Fatalf("publish old artifact: %v", putErr)
	}

	collected := make(chan error, 1)

	go func() { _, err := collector.Collect(t.Context()); collected <- err }()

	<-metadata.selected

	defer func() {
		select {
		case <-metadata.resume:
		default:
			close(metadata.resume)
		}
	}()
	// GC has selected its old unpinned record. A second instance must not publish
	// a pin now and allow that new record to be deleted using the stale selection.
	ctx, cancel := context.WithTimeout(t.Context(), 50*time.Millisecond)
	defer cancel()

	input.ExecutionID, input.Pinned, input.ExpiresAt = "new", true, time.Time{}

	_, putErr2 := publisher.Put(ctx, input, bytes.NewBufferString("same"), 100)
	if !errors.Is(putErr2, context.DeadlineExceeded) {
		t.Fatalf("publication during selected GC error=%v, want lifecycle lock timeout", putErr2)
	}

	ctx, cancelRetention := context.WithTimeout(t.Context(), 50*time.Millisecond)
	defer cancelRetention()

	retainExecutionErr := publisher.RetainExecution(ctx, "old", true, time.Time{})
	if !errors.Is(retainExecutionErr, context.DeadlineExceeded) {
		t.Fatalf("retention during selected GC error=%v, want lifecycle lock timeout", retainExecutionErr)
	}

	close(metadata.resume)

	operationErr := <-collected
	if operationErr != nil {
		t.Fatalf("complete collection: %v", operationErr)
	}

	record, err := publisher.Put(t.Context(), input, bytes.NewBufferString("same"), 100)
	if err != nil {
		t.Fatalf("publish after collection: %v", err)
	}

	_, collectErr := collector.Collect(t.Context())
	if collectErr != nil {
		t.Fatalf("collect pinned replacement: %v", collectErr)
	}

	file, current, err := publisher.Open(t.Context(), record.Reference)
	if err != nil {
		t.Fatalf("new pinned publication disappeared: %v", err)
	}

	closeErr := file.Close()
	if closeErr != nil {
		t.Fatalf("close published file: %v", closeErr)
	}

	if !current.Pinned {
		t.Fatal("new artifact lost its pin")
	}
}

func TestLifecycleLockCoordinatesProcesses(t *testing.T) {
	if root := os.Getenv("SNAPFORGE_ARTIFACT_LOCK_TEST_ROOT"); root != "" {
		store, err := New(root, &memoryMetadata{}, 1024)
		if err != nil {
			t.Fatalf("open subprocess store: %v", err)
		}

		ctx, cancel := context.WithTimeout(t.Context(), 50*time.Millisecond)
		defer cancel()

		lock, err := store.lockLifecycle(ctx)
		if lock != nil {
			closeCloseErr := lock.Close()
			if closeCloseErr != nil {
				t.Errorf("close unexpected lock: %v", closeCloseErr)
			}
		}

		if !errors.Is(err, context.DeadlineExceeded) {
			t.Fatalf("cross-process lock error=%v, want deadline", err)
		}

		return
	}

	root := t.TempDir()

	store, err := New(root, &memoryMetadata{}, 1024)
	if err != nil {
		t.Fatalf("create parent store: %v", err)
	}

	lock, err := store.lockLifecycle(t.Context())
	if err != nil {
		t.Fatalf("hold parent lifecycle lock: %v", err)
	}

	defer func() {
		closeErr2 := lock.Close()
		if closeErr2 != nil {
			t.Errorf("release parent lock: %v", closeErr2)
		}
	}()

	command := exec.CommandContext(t.Context(), os.Args[0], "-test.run=^TestLifecycleLockCoordinatesProcesses$")

	command.Env = append(os.Environ(), "SNAPFORGE_ARTIFACT_LOCK_TEST_ROOT="+root)

	combinedOutputOutput, combinedOutputErr := command.CombinedOutput()
	if combinedOutputErr != nil {
		t.Fatalf("subprocess lifecycle check: %v: %s", combinedOutputErr, combinedOutputOutput)
	}
}
