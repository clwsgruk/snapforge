package jsonfile

import (
	"os"
	"path/filepath"
	"testing"
)

func TestWriteAndRead(t *testing.T) {
	path := filepath.Join(t.TempDir(), "nested", "state.json")
	want := map[string]any{"status": "ready", "count": 2}
	if err := Write(path, want, 0o640); err != nil {
		t.Fatalf("Write() failed: %v", err)
	}
	var got map[string]any
	if err := Read(path, &got); err != nil {
		t.Fatalf("Read() failed: %v", err)
	}
	if got["status"] != "ready" || got["count"] != float64(2) {
		t.Fatalf("got=%#v", got)
	}
	info, err := os.Stat(path)
	if err != nil {
		t.Fatalf("stat written file: %v", err)
	}
	if info.Mode().Perm() != 0o640 {
		t.Fatalf("mode=%o", info.Mode().Perm())
	}
}

func TestMarshalFailurePreservesExistingFile(t *testing.T) {
	path := filepath.Join(t.TempDir(), "state.json")
	if err := os.WriteFile(path, []byte("original\n"), 0o600); err != nil {
		t.Fatalf("write original file: %v", err)
	}
	if err := Write(path, make(chan int), 0o640); err == nil {
		t.Fatal("expected marshal failure")
	}
	data, err := os.ReadFile(path)
	if err != nil {
		t.Fatalf("read preserved file: %v", err)
	}
	if string(data) != "original\n" {
		t.Fatalf("existing content changed: %q", data)
	}
}
