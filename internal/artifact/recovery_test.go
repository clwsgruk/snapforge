package artifact_test

import (
	"context"
	"errors"
	"io"
	"os"
	"path/filepath"
	"strings"
	"testing"
	"time"

	"github.com/clwsgruk/snapforge/internal/artifact"
	"github.com/clwsgruk/snapforge/internal/state"
)

var errInjectedMetadata = errors.New("injected metadata failure")

type failingMetadata struct {
	artifact.Metadata
	recordError error
	deleteError error
	published   artifact.Record
	deleted     []string
}

func (m *failingMetadata) RecordArtifact(ctx context.Context, record artifact.Record) error {
	m.published = record
	if m.recordError != nil {
		return m.recordError
	}

	return m.Metadata.RecordArtifact(ctx, record)
}

func (m *failingMetadata) DeleteArtifact(ctx context.Context, reference string) error {
	m.deleted = append(m.deleted, reference)
	if m.deleteError != nil {
		return m.deleteError
	}

	return m.Metadata.DeleteArtifact(ctx, reference)
}

func TestPublicationMetadataFailurePreservesBlobAndSupportsRetry(t *testing.T) {
	for _, test := range []struct {
		name   string
		shared bool
	}{
		{name: "new unrecorded blob"},
		{name: "blob already pinned by another execution", shared: true},
	} {
		t.Run(test.name, func(t *testing.T) {
			metadata := recoveryMetadata(t)
			root := t.TempDir()

			store, err := artifact.New(root, metadata, 1024)
			if err != nil {
				t.Fatalf("create artifact store: %v", err)
			}

			const content = "shared artifact content"
			if test.shared {
				_, err := store.Put(t.Context(), artifact.Record{ExecutionID: "existing", Repository: "example/repo", Kind: "log", Pinned: true}, strings.NewReader(content), 100)
				if err != nil {
					t.Fatalf("publish existing owner: %v", err)
				}
			}

			input := artifact.Record{ExecutionID: "retry", Repository: "example/repo", Kind: "log", Pinned: true}
			metadata.recordError = errInjectedMetadata

			result, err := store.Put(t.Context(), input, strings.NewReader(content), 100)
			if !errors.Is(err, errInjectedMetadata) || result != (artifact.Record{}) {
				t.Fatalf("failed publication = %+v, %v; want empty record and injected cause", result, err)
			}

			published := metadata.published

			stored, lookupErr := metadata.Artifact(t.Context(), published.Reference)
			if test.shared {
				if lookupErr != nil || stored.ExecutionID != "existing" || !stored.Pinned {
					t.Errorf("existing owner's metadata = %+v, %v; want existing pinned owner", stored, lookupErr)
				}
			} else if lookupErr == nil {
				t.Error("failed new publication unexpectedly recorded metadata")
			}

			temporaryPaths, globErr := filepath.Glob(filepath.Join(root, ".artifact-*"))
			if globErr != nil || len(temporaryPaths) != 0 {
				t.Errorf("temporary files = %v, %v; want none", temporaryPaths, globErr)
			}

			blob, err := os.ReadFile(published.Path)
			if err != nil || string(blob) != content {
				t.Fatalf("published blob = %q, %v; want preserved content", blob, err)
			}

			usage, err := metadata.ArtifactUsage(t.Context())
			if err != nil {
				t.Fatalf("read metadata usage: %v", err)
			}

			wantUsage := int64(0)
			if test.shared {
				wantUsage = int64(len(content))
			}

			if usage != wantUsage {
				t.Errorf("usage = %d, want %d", usage, wantUsage)
			}

			if removed, err := store.Collect(t.Context()); err != nil || removed != 0 {
				t.Fatalf("collect partial publication = %d, %v; want no removal", removed, err)
			}

			if _, err := os.Stat(published.Path); err != nil {
				t.Fatalf("collect removed unrecorded or shared blob: %v", err)
			}

			metadata.recordError = nil

			retried, err := store.Put(t.Context(), input, strings.NewReader(content), 100)
			if err != nil || retried.Reference != published.Reference {
				t.Fatalf("retry = %+v, %v; want same reference %q", retried, err, published.Reference)
			}

			file, _, err := store.Open(t.Context(), retried.Reference)
			if err != nil {
				t.Fatalf("open retried publication: %v", err)
			}

			got, readErr := io.ReadAll(file)

			closeErr := file.Close()
			if string(got) != content || readErr != nil || closeErr != nil {
				t.Fatalf("retried content = %q, read %v, close %v", got, readErr, closeErr)
			}

			if test.shared {
				if err := store.RetainExecution(t.Context(), "existing", false, time.Now().Add(-time.Hour)); err != nil {
					t.Fatalf("release previous owner: %v", err)
				}

				if removed, err := store.Collect(t.Context()); removed != 0 || err != nil {
					t.Errorf("collect after previous owner release = %d, %v; retry owner must retain blob", removed, err)
				}
			}
		})
	}
}

func TestCollectionMetadataDeleteFailureIsRecoverableOnRetry(t *testing.T) {
	metadata := recoveryMetadata(t)

	store, err := artifact.New(t.TempDir(), metadata, 1024)
	if err != nil {
		t.Fatalf("create artifact store: %v", err)
	}

	record, err := store.Put(t.Context(), artifact.Record{ExecutionID: "expired", Repository: "example/repo", Kind: "log", ExpiresAt: time.Now().Add(-time.Hour)}, strings.NewReader("expired content"), 100)
	if err != nil {
		t.Fatalf("publish expired artifact: %v", err)
	}

	metadata.deleteError = errInjectedMetadata

	removed, err := store.Collect(t.Context())
	if removed != 0 || !errors.Is(err, errInjectedMetadata) {
		t.Fatalf("failed collection = %d, %v; want zero completed deletions and injected cause", removed, err)
	}

	if _, err := os.Stat(record.Path); !errors.Is(err, os.ErrNotExist) {
		t.Errorf("blob stat = %v, want absent", err)
	}

	if retained, err := metadata.Artifact(t.Context(), record.Reference); err != nil || retained.Reference != record.Reference {
		t.Fatalf("metadata after unlink = %+v, %v; want retained row", retained, err)
	}

	if file, _, err := store.Open(t.Context(), record.Reference); !errors.Is(err, os.ErrNotExist) {
		if file != nil {
			_ = file.Close()
		}

		t.Errorf("open partial deletion = %v, want missing blob", err)
	}

	metadata.deleteError = nil

	removed, err = store.Collect(t.Context())
	if removed != 1 || err != nil {
		t.Fatalf("retry collection = %d, %v; want one completed deletion", removed, err)
	}

	if _, err := metadata.Artifact(t.Context(), record.Reference); err == nil {
		t.Error("retry retained artifact metadata")
	}

	if len(metadata.deleted) != 2 || metadata.deleted[0] != record.Reference || metadata.deleted[1] != record.Reference {
		t.Errorf("delete attempts = %v, want same reference twice", metadata.deleted)
	}
}

func recoveryMetadata(t *testing.T) *failingMetadata {
	t.Helper()

	store, err := state.New(t.TempDir())
	if err != nil {
		t.Fatalf("create real metadata store: %v", err)
	}

	t.Cleanup(func() {
		if err := store.Close(); err != nil {
			t.Errorf("close metadata store: %v", err)
		}
	})

	return &failingMetadata{Metadata: store}
}
