package artifact

import (
	"io"
	"math"
	"strings"
	"testing"
)

func TestPutMaximumLimitPreservesNonemptyStream(t *testing.T) {
	store, err := New(t.TempDir(), &singleOwnerMetadata{}, 1024)
	if err != nil {
		t.Fatalf("create store: %v", err)
	}

	const content = "nonempty artifact"

	record, err := store.Put(t.Context(), Record{ExecutionID: "execution", Repository: "example/repo", Kind: "log"}, strings.NewReader(content), math.MaxInt64)
	if err != nil {
		t.Fatalf("publish with maximum limit: %v", err)
	}

	if record.Size != int64(len(content)) {
		t.Errorf("size = %d, want %d", record.Size, len(content))
	}

	file, _, err := store.Open(t.Context(), record.Reference)
	if err != nil {
		t.Fatalf("open artifact: %v", err)
	}

	got, readErr := io.ReadAll(file)

	closeErr := file.Close()
	if readErr != nil || closeErr != nil {
		t.Fatalf("read artifact: %v; close: %v", readErr, closeErr)
	}

	if string(got) != content {
		t.Errorf("content = %q, want %q", got, content)
	}
}
