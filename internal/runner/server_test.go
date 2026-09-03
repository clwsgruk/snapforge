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

func TestPrepareSharedDirectoryAcceptsExistingGroupWritableDirectory(t *testing.T) {
	path := filepath.Join(t.TempDir(), "output")
	if err := os.Mkdir(path, 0o770); err != nil {
		t.Fatalf("create shared directory: %v", err)
	}
	if err := os.Chmod(path, 0o770); err != nil {
		t.Fatalf("set shared directory mode: %v", err)
	}
	if err := prepareSharedDirectory(path); err != nil {
		t.Fatalf("prepareSharedDirectory(%q) failed: %v", path, err)
	}
}

func TestPrepareSharedDirectoryRejectsExistingPrivateDirectory(t *testing.T) {
	path := filepath.Join(t.TempDir(), "output")
	if err := os.Mkdir(path, 0o700); err != nil {
		t.Fatalf("create private directory: %v", err)
	}
	if err := prepareSharedDirectory(path); err == nil {
		t.Fatalf("prepareSharedDirectory(%q) succeeded, want group access error", path)
	}
}

func TestPrepareSharedDirectoryCreatesSetgidDirectory(t *testing.T) {
	path := filepath.Join(t.TempDir(), "output")
	if err := prepareSharedDirectory(path); err != nil {
		t.Fatalf("prepareSharedDirectory(%q) failed: %v", path, err)
	}
	info, err := os.Stat(path)
	if err != nil {
		t.Fatalf("stat shared directory: %v", err)
	}
	if info.Mode().Perm() != 0o770 || info.Mode()&os.ModeSetgid == 0 {
		t.Fatalf("shared directory mode = %v, want setgid 0770", info.Mode())
	}
}

func TestPrepareSnapcraftDirectoryAddsTraverseOnly(t *testing.T) {
	path := filepath.Join(t.TempDir(), "workspace")
	if err := os.Mkdir(path, 0o770); err != nil {
		t.Fatalf("create workspace: %v", err)
	}
	if err := os.Chmod(path, 0o770|os.ModeSetgid); err != nil {
		t.Fatalf("set workspace mode: %v", err)
	}
	if err := prepareSnapcraftDirectory(path); err != nil {
		t.Fatalf("prepareSnapcraftDirectory(%q) failed: %v", path, err)
	}
	info, err := os.Stat(path)
	if err != nil {
		t.Fatalf("stat workspace: %v", err)
	}
	if info.Mode().Perm() != 0o771 || info.Mode()&os.ModeSetgid == 0 {
		t.Fatalf("workspace mode = %v, want setgid 0771", info.Mode())
	}
}
