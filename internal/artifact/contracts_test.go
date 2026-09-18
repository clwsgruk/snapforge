package artifact

import (
	"bytes"
	"errors"
	"io"
	"os"
	"path/filepath"
	"testing"
	"time"
)

var errStreamInterrupted = errors.New("stream interrupted")

type interruptedArtifactReader struct{}

func (interruptedArtifactReader) Read([]byte) (int, error) { return 0, errStreamInterrupted }

func TestNewDependenciesAndCapacity(t *testing.T) {
	for _, tc := range []struct {
		name            string
		missingRoot     bool
		dotRoot         bool
		missingMetadata bool
		capacity        int64
		wantCapacity    int64
		wantError       error
	}{
		{name: "missing root", missingRoot: true, wantError: errMissingStoreDependencies},
		{name: "dot root", dotRoot: true, wantError: errMissingStoreDependencies},
		{name: "missing metadata", missingMetadata: true, wantError: errMissingStoreDependencies},
		{name: "zero capacity defaults", wantCapacity: DefaultCapacity},
		{name: "negative capacity defaults", capacity: -1, wantCapacity: DefaultCapacity},
		{name: "explicit capacity", capacity: 1024, wantCapacity: 1024},
	} {
		t.Run(tc.name, func(t *testing.T) {
			root := t.TempDir()
			if tc.missingRoot {
				root = ""
			}

			if tc.dotRoot {
				root = "."
			}

			var metadata Metadata = &singleOwnerMetadata{}
			if tc.missingMetadata {
				metadata = nil
			}

			store, err := New(root, metadata, tc.capacity)
			if !errors.Is(err, tc.wantError) {
				t.Fatalf("New() error = %v, want %v", err, tc.wantError)
			}

			if tc.wantError != nil {
				if store != nil {
					t.Errorf("rejected store = %+v, want nil", store)
				}

				return
			}

			if store.capacity != tc.wantCapacity {
				t.Errorf("capacity = %d, want %d", store.capacity, tc.wantCapacity)
			}
		})
	}
}

func TestPutStreamContracts(t *testing.T) {
	for _, tc := range []struct {
		name         string
		missingField string
		data         string
		limit        int64
		interrupted  bool
		wantError    error
	}{
		{
			name:         "missing execution",
			missingField: "execution",
			limit:        4,
			wantError:    errIncompleteArtifact,
		},
		{
			name:         "missing repository",
			missingField: "repository",
			limit:        4,
			wantError:    errIncompleteArtifact,
		},
		{
			name:         "missing kind",
			missingField: "kind",
			limit:        4,
			wantError:    errIncompleteArtifact,
		},
		{name: "zero limit", wantError: errInvalidSizeLimit},
		{name: "negative limit", limit: -1, wantError: errInvalidSizeLimit},
		{name: "empty stream", limit: 4},
		{name: "exact limit", data: "four", limit: 4},
		{
			name:      "one byte over",
			data:      "fives",
			limit:     4,
			wantError: errArtifactTooLarge,
		},
		{
			name:        "reader error",
			limit:       4,
			interrupted: true,
			wantError:   errStreamInterrupted,
		},
	} {
		t.Run(tc.name, func(t *testing.T) {
			root := t.TempDir()
			metadata := &singleOwnerMetadata{}

			store, err := New(root, metadata, 1024)
			if err != nil {
				t.Fatalf("create store: %v", err)
			}

			input := Record{ExecutionID: "execution", Repository: "example/repo", Kind: "log"}

			switch tc.missingField {
			case "execution":
				input.ExecutionID = ""
			case "repository":
				input.Repository = ""
			case "kind":
				input.Kind = ""
			}

			var reader io.Reader = bytes.NewBufferString(tc.data)
			if tc.interrupted {
				reader = interruptedArtifactReader{}
			}

			record, err := store.Put(t.Context(), input, reader, tc.limit)
			if !errors.Is(err, tc.wantError) {
				t.Fatalf("Put() error = %v, want %v", err, tc.wantError)
			}

			temporary, err := filepath.Glob(filepath.Join(root, ".artifact-*"))
			if err != nil {
				t.Fatalf("find temporary files: %v", err)
			}

			if len(temporary) != 0 {
				t.Errorf("temporary files remain: %v", temporary)
			}

			if tc.wantError != nil {
				if len(metadata.records) != 0 {
					t.Errorf("rejected stream recorded metadata: %+v", metadata.records)
				}

				return
			}

			if record.Size != int64(len(tc.data)) {
				t.Errorf("size = %d, want %d", record.Size, len(tc.data))
			}

			file, current, err := store.Open(t.Context(), record.Reference)
			if err != nil {
				t.Fatalf("open published stream: %v", err)
			}

			t.Cleanup(func() {
				if err := file.Close(); err != nil {
					t.Errorf("close published stream: %v", err)
				}
			})

			data, err := io.ReadAll(file)
			if err != nil {
				t.Fatalf("read published stream: %v", err)
			}

			if string(data) != tc.data {
				t.Errorf("content = %q, want %q", data, tc.data)
			}

			if current != record {
				t.Errorf("metadata = %+v, want %+v", current, record)
			}
		})
	}
}

func TestOpenRejectsInvalidMetadataPaths(t *testing.T) {
	for _, tc := range []struct {
		name         string
		pathKind     string
		reference    string
		absentRecord bool
		wantError    error
	}{
		{
			name:         "missing record",
			reference:    "artifact://sha256/missing",
			absentRecord: true,
			wantError:    errNotFound,
		},
		{
			name:      "invalid reference",
			reference: "other://value",
			pathKind:  "inside",
			wantError: errInvalidArtifactPath,
		},
		{
			name:      "unclean path",
			reference: "artifact://sha256/value",
			pathKind:  "unclean",
			wantError: errInvalidArtifactPath,
		},
		{
			name:      "outside root",
			reference: "artifact://sha256/value",
			pathKind:  "outside",
			wantError: errInvalidArtifactPath,
		},
		{
			name:      "missing blob",
			reference: "artifact://sha256/value",
			pathKind:  "inside",
			wantError: os.ErrNotExist,
		},
	} {
		t.Run(tc.name, func(t *testing.T) {
			root := t.TempDir()
			metadata := &singleOwnerMetadata{records: map[string]Record{}}

			store, err := New(root, metadata, 1024)
			if err != nil {
				t.Fatalf("create store: %v", err)
			}

			path := filepath.Join(root, "missing")

			switch tc.pathKind {
			case "unclean":
				path = root + "/sha256/../missing"
			case "outside":
				path = filepath.Join(t.TempDir(), "missing")
			}

			if !tc.absentRecord {
				metadata.records[tc.reference] = Record{Path: path}
			}

			file, _, err := store.Open(t.Context(), tc.reference)
			if !errors.Is(err, tc.wantError) {
				t.Errorf("Open() error = %v, want %v", err, tc.wantError)
			}

			if file != nil {
				if err := file.Close(); err != nil {
					t.Errorf("close unexpected file: %v", err)
				}

				t.Error("Open() returned a file for rejected metadata")
			}
		})
	}
}

func TestCollectRetentionAndQuota(t *testing.T) {
	for _, tc := range []struct {
		name          string
		size          int
		pinned        bool
		expired       bool
		removeBlob    bool
		wantRemoved   int
		wantRemaining bool
	}{
		{name: "below threshold", size: 89, wantRemaining: true},
		{name: "exact threshold", size: 90, wantRemaining: true},
		{name: "above threshold", size: 91, wantRemoved: 1},
		{
			name:          "pinned above threshold",
			size:          91,
			pinned:        true,
			wantRemaining: true,
		},
		{
			name:        "expired below threshold",
			size:        1,
			expired:     true,
			wantRemoved: 1,
		},
		{
			name:          "expired pin preserved",
			size:          1,
			expired:       true,
			pinned:        true,
			wantRemaining: true,
		},
		{
			name:        "already missing expired blob",
			size:        1,
			expired:     true,
			removeBlob:  true,
			wantRemoved: 1,
		},
	} {
		t.Run(tc.name, func(t *testing.T) {
			metadata := &singleOwnerMetadata{}

			store, err := New(t.TempDir(), metadata, 100)
			if err != nil {
				t.Fatalf("create store: %v", err)
			}

			input := Record{ExecutionID: "execution", Repository: "example/repo", Kind: "log", Pinned: tc.pinned}
			if tc.expired {
				input.ExpiresAt = time.Now().Add(-time.Hour)
			}

			record, err := store.Put(t.Context(), input, bytes.NewReader(bytes.Repeat([]byte("x"), tc.size)), 100)
			if err != nil {
				t.Fatalf("publish candidate: %v", err)
			}

			if tc.removeBlob {
				if err := os.Remove(record.Path); err != nil {
					t.Fatalf("remove candidate blob: %v", err)
				}
			}

			removed, err := store.Collect(t.Context())
			if err != nil {
				t.Fatalf("Collect(): %v", err)
			}

			if removed != tc.wantRemoved {
				t.Errorf("removed = %d, want %d", removed, tc.wantRemoved)
			}

			_, present := metadata.records[record.Reference]
			if present != tc.wantRemaining {
				t.Errorf("metadata present = %v, want %v", present, tc.wantRemaining)
			}

			_, err = os.Stat(record.Path)
			if tc.wantRemaining && err != nil {
				t.Errorf("retained blob: %v", err)
			}

			if !tc.wantRemaining && !errors.Is(err, os.ErrNotExist) {
				t.Errorf("removed blob stat error = %v, want not exist", err)
			}
		})
	}
}

func TestCollectRemovesOldestAndStopsAtQuotaTarget(t *testing.T) {
	metadata := &singleOwnerMetadata{}

	store, err := New(t.TempDir(), metadata, 100)
	if err != nil {
		t.Fatalf("create store: %v", err)
	}

	base := time.Date(2026, time.January, 1, 0, 0, 0, 0, time.UTC)

	var records []Record

	for _, input := range []struct {
		content byte
		size    int
		created time.Time
	}{
		{content: 'n', size: 36, created: base.Add(2 * time.Hour)},
		{content: 'o', size: 20, created: base},
		{content: 'm', size: 35, created: base.Add(time.Hour)},
	} {
		record, err := store.Put(t.Context(), Record{ExecutionID: "execution", Repository: "example/repo", Kind: "log", CreatedAt: input.created}, bytes.NewReader(bytes.Repeat([]byte{input.content}, input.size)), 100)
		if err != nil {
			t.Fatalf("publish quota fixture: %v", err)
		}

		records = append(records, record)
	}

	removed, err := store.Collect(t.Context())
	if err != nil {
		t.Fatalf("collect quota: %v", err)
	}

	if removed != 1 {
		t.Errorf("removed = %d, want oldest record only", removed)
	}

	for i, record := range records {
		_, present := metadata.records[record.Reference]
		if want := i != 1; present != want {
			t.Errorf("record created %v present = %v, want %v", record.CreatedAt, present, want)
		}
	}

	usage, err := metadata.ArtifactUsage(t.Context())
	if err != nil {
		t.Fatalf("read remaining usage: %v", err)
	}

	if usage != 71 {
		t.Errorf("remaining bytes = %d, want 71", usage)
	}
}
