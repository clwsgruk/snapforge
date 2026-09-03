package runner

import (
	"os"
	"path/filepath"
	"testing"
)

func TestPrepareRootSetsSharedMode(t *testing.T) {
	path := filepath.Join(t.TempDir(), "runner")
	root, err := prepareRoot(path)
	if err != nil {
		t.Fatalf("prepareRoot(%q) failed: %v", path, err)
	}
	info, err := os.Stat(root)
	if err != nil {
		t.Fatalf("stat runner root: %v", err)
	}
	if info.Mode().Perm() != 0o770 || info.Mode()&os.ModeSetgid == 0 {
		t.Fatalf("runner root mode = %v, want setgid 0770", info.Mode())
	}
}
