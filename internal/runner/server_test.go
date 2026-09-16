package runner

import (
	"io/fs"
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
	if err := prepareSnapcraftDirectory(t.Context(), path); err != nil {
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

func TestPrepareSnapcraftDirectoryRestoresTrackedFileModes(t *testing.T) {
	t.Parallel()
	path := filepath.Join(t.TempDir(), "workspace")
	if err := os.Mkdir(path, 0o770); err != nil {
		t.Fatalf("create workspace: %v", err)
	}
	if err := runGitIn(t.Context(), path, "init"); err != nil {
		t.Fatalf("initialize Git workspace: %v", err)
	}
	regular, executable := filepath.Join(path, "regular"), filepath.Join(path, "executable")
	if err := os.WriteFile(regular, []byte("regular"), 0o660); err != nil {
		t.Fatalf("write regular file: %v", err)
	}
	if err := os.WriteFile(executable, []byte("#!/bin/sh\n"), 0o770); err != nil {
		t.Fatalf("write executable file: %v", err)
	}
	if err := os.Chmod(regular, 0o660); err != nil {
		t.Fatalf("set regular mode: %v", err)
	}
	if err := os.Chmod(executable, 0o770); err != nil {
		t.Fatalf("set executable mode: %v", err)
	}
	if err := runGitIn(t.Context(), path, "add", "regular", "executable"); err != nil {
		t.Fatalf("index workspace files: %v", err)
	}
	if err := prepareSnapcraftDirectory(t.Context(), path); err != nil {
		t.Fatalf("prepareSnapcraftDirectory(%q) failed: %v", path, err)
	}
	for file, want := range map[string]fs.FileMode{regular: 0o644, executable: 0o755} {
		info, err := os.Stat(file)
		if err != nil {
			t.Fatalf("stat %q: %v", file, err)
		}
		if info.Mode().Perm() != want {
			t.Fatalf("mode for %q = %v, want %v", file, info.Mode().Perm(), want)
		}
	}
}

func TestLocalCommandsMakesExistingLogReadableToHarness(t *testing.T) {
	t.Parallel()
	directory := t.TempDir()
	logPath := filepath.Join(directory, "validation.log")
	if err := os.WriteFile(logPath, []byte("old"), 0o600); err != nil {
		t.Fatalf("seed private validation log: %v", err)
	}
	if _, _, err := (localCommands{}).Run(t.Context(), Command{Name: "true", Directory: directory, LogPath: logPath}); err != nil {
		t.Fatalf("run validation command: %v", err)
	}
	info, err := os.Stat(logPath)
	if err != nil {
		t.Fatalf("stat validation log: %v", err)
	}
	if info.Mode().Perm() != 0o644 {
		t.Fatalf("validation log mode = %v, want 0644", info.Mode().Perm())
	}
}

func TestPrepareNestedSnapcraftProjectRestoresOwningWorktreeModes(t *testing.T) {
	t.Parallel()
	workspace := t.TempDir()
	if err := runGitIn(t.Context(), workspace, "init"); err != nil {
		t.Fatalf("initialize nested project worktree: %v", err)
	}
	project := filepath.Join(workspace, "sdk")
	if err := os.Mkdir(project, 0o770); err != nil {
		t.Fatalf("create nested SDK project: %v", err)
	}
	path := filepath.Join(project, "snapcraft.yaml")
	if err := os.WriteFile(path, []byte("name: sdk\n"), 0o660); err != nil {
		t.Fatalf("write nested project manifest: %v", err)
	}
	if err := os.Chmod(path, 0o660); err != nil {
		t.Fatalf("seed group restricted manifest mode: %v", err)
	}
	if err := runGitIn(t.Context(), workspace, "add", "sdk/snapcraft.yaml"); err != nil {
		t.Fatalf("track nested project manifest: %v", err)
	}
	if err := prepareSnapcraftDirectory(t.Context(), project); err != nil {
		t.Fatalf("prepare nested Snapcraft project: %v", err)
	}
	info, err := os.Stat(path)
	if err != nil || info.Mode().Perm() != 0o644 {
		t.Fatalf("nested project file mode=%v error=%v, want 0644", info, err)
	}
}
