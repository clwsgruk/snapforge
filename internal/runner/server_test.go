package runner

import (
	"os"
	"path/filepath"
	"slices"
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

func TestGitArgumentsTrustOnlyJobDirectory(t *testing.T) {
	workspace := filepath.Join(t.TempDir(), "workspace")
	arguments := gitArguments(workspace, "status", "--porcelain")
	wantConfig := "safe.directory=" + workspace
	if !slices.Contains(arguments, wantConfig) {
		t.Fatalf("Git arguments = %q, want %q", arguments, wantConfig)
	}
	if slices.Contains(arguments, "safe.directory=*") {
		t.Fatalf("Git arguments = %q, must not trust every directory", arguments)
	}
}
