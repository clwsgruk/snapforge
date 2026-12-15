package workerprocess

import (
	"errors"
	"os"
	"path/filepath"
	"testing"
)

func TestOptionalFileBoundaries(t *testing.T) {
	path := filepath.Join(t.TempDir(), "input")
	if data, err := ReadOptionalFile(path, 4); data != nil || err != nil {
		t.Fatalf("missing file = %q, %v", data, err)
	}

	if err := WriteFile(path, []byte("café")); err != nil {
		t.Fatal(err)
	}

	if data, err := ReadOptionalFile(path, 5); string(data) != "café" || err != nil {
		t.Fatalf("at limit = %q, %v", data, err)
	}

	if data, err := ReadOptionalFile(path, 4); data != nil || !errors.Is(err, errFileTooLarge) {
		t.Fatalf("over limit = %q, %v", data, err)
	}
}

func TestFailedReplacementCleansTemporaryFile(t *testing.T) {
	dir := t.TempDir()

	target := filepath.Join(dir, "existing")
	if err := os.Mkdir(target, 0o700); err != nil {
		t.Fatal(err)
	}

	if err := WriteFile(target, []byte("unpublished")); err == nil {
		t.Fatal("replaced directory")
	}

	if files, err := os.ReadDir(dir); err != nil || len(files) != 1 || !files[0].IsDir() || files[0].Name() != "existing" {
		t.Fatalf("after failed rename: %v, %v", files, err)
	}
}
