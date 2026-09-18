package runner

import (
	"errors"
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

func TestPrepareRootResolvesRelativeDirectory(t *testing.T) {
	workingDirectory := t.TempDir()
	t.Chdir(workingDirectory)

	root, err := prepareRoot("runner")
	if err != nil {
		t.Fatalf("prepare relative runner root: %v", err)
	}

	if want := filepath.Join(workingDirectory, "runner"); root != want {
		t.Fatalf("root = %q, want %q", root, want)
	}
}

func TestPrepareRootRejectsEmptyOrFilesystemRoots(t *testing.T) {
	for _, test := range []struct {
		name string
		path string
	}{
		{name: "empty", path: ""},
		{name: "filesystem root", path: "/"},
		{name: "cleaned filesystem root", path: "/tmp/.."},
	} {
		t.Run(test.name, func(t *testing.T) {
			root, err := prepareRoot(test.path)
			if !errors.Is(err, errInvalidRoot) || root != "" {
				t.Fatalf("prepareRoot(%q) = %q, %v; want empty root and errInvalidRoot", test.path, root, err)
			}
		})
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

	mkdirErr := os.Mkdir(path, 0o770)
	if mkdirErr != nil {
		t.Fatalf("create shared directory: %v", mkdirErr)
	}

	chmodErr := os.Chmod(path, 0o770)
	if chmodErr != nil {
		t.Fatalf("set shared directory mode: %v", chmodErr)
	}

	prepareSharedDirectoryErr := prepareSharedDirectory(path)
	if prepareSharedDirectoryErr != nil {
		t.Fatalf("prepareSharedDirectory(%q) failed: %v", path, prepareSharedDirectoryErr)
	}
}

func TestPrepareSharedDirectoryRejectsExistingPrivateDirectory(t *testing.T) {
	path := filepath.Join(t.TempDir(), "output")

	mkdirErr := os.Mkdir(path, 0o700)
	if mkdirErr != nil {
		t.Fatalf("create private directory: %v", mkdirErr)
	}

	prepareSharedDirectoryErr := prepareSharedDirectory(path)
	if !errors.Is(prepareSharedDirectoryErr, errInvalidSharedPermissions) {
		t.Errorf("prepareSharedDirectory(%q) error = %v, want group access error", path, prepareSharedDirectoryErr)
	}
}

func TestPrepareSharedDirectoryCreatesSetgidDirectory(t *testing.T) {
	path := filepath.Join(t.TempDir(), "output")

	prepareSharedDirectoryErr := prepareSharedDirectory(path)
	if prepareSharedDirectoryErr != nil {
		t.Fatalf("prepareSharedDirectory(%q) failed: %v", path, prepareSharedDirectoryErr)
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

	mkdirErr := os.Mkdir(path, 0o770)
	if mkdirErr != nil {
		t.Fatalf("create workspace: %v", mkdirErr)
	}

	chmodErr := os.Chmod(path, 0o770|os.ModeSetgid)
	if chmodErr != nil {
		t.Fatalf("set workspace mode: %v", chmodErr)
	}

	prepareSnapcraftDirectoryErr := prepareSnapcraftDirectory(t.Context(), path)
	if prepareSnapcraftDirectoryErr != nil {
		t.Fatalf("prepareSnapcraftDirectory(%q) failed: %v", path, prepareSnapcraftDirectoryErr)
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

	mkdirErr := os.Mkdir(path, 0o770)
	if mkdirErr != nil {
		t.Fatalf("create workspace: %v", mkdirErr)
	}

	runGitInErr := runGitIn(t.Context(), path, "init")
	if runGitInErr != nil {
		t.Fatalf("initialize Git workspace: %v", runGitInErr)
	}

	regular, executable := filepath.Join(path, "regular"), filepath.Join(path, "executable")

	writeFileErr := os.WriteFile(regular, []byte("regular"), 0o660)
	if writeFileErr != nil {
		t.Fatalf("write regular file: %v", writeFileErr)
	}

	writeFileErr2 := os.WriteFile(executable, []byte("#!/bin/sh\n"), 0o770)
	if writeFileErr2 != nil {
		t.Fatalf("write executable file: %v", writeFileErr2)
	}

	chmodErr := os.Chmod(regular, 0o660)
	if chmodErr != nil {
		t.Fatalf("set regular mode: %v", chmodErr)
	}

	chmodErr2 := os.Chmod(executable, 0o770)
	if chmodErr2 != nil {
		t.Fatalf("set executable mode: %v", chmodErr2)
	}

	runGitInErr2 := runGitIn(t.Context(), path, "add", "regular", "executable")
	if runGitInErr2 != nil {
		t.Fatalf("index workspace files: %v", runGitInErr2)
	}

	prepareSnapcraftDirectoryErr := prepareSnapcraftDirectory(t.Context(), path)
	if prepareSnapcraftDirectoryErr != nil {
		t.Fatalf("prepareSnapcraftDirectory(%q) failed: %v", path, prepareSnapcraftDirectoryErr)
	}

	for _, tc := range []struct {
		name string
		path string
		want fs.FileMode
	}{
		{name: "regular tracked file", path: regular, want: 0o644},
		{name: "executable tracked file", path: executable, want: 0o755},
	} {
		t.Run(tc.name, func(t *testing.T) {
			info, err := os.Stat(tc.path)
			if err != nil {
				t.Fatalf("stat %q: %v", tc.path, err)
			}

			if info.Mode().Perm() != tc.want {
				t.Errorf("mode for %q = %v, want %v", tc.path, info.Mode().Perm(), tc.want)
			}
		})
	}
}

func TestLocalCommandsMakesExistingLogReadableToHarness(t *testing.T) {
	t.Parallel()
	directory := t.TempDir()
	logPath := filepath.Join(directory, "validation.log")

	writeFileErr := os.WriteFile(logPath, []byte("old"), 0o600)
	if writeFileErr != nil {
		t.Fatalf("seed private validation log: %v", writeFileErr)
	}

	_, _, runErr := (localCommands{}).Run(t.Context(), Command{Name: "true", Directory: directory, LogPath: logPath})
	if runErr != nil {
		t.Fatalf("run validation command: %v", runErr)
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

	runGitInErr := runGitIn(t.Context(), workspace, "init")
	if runGitInErr != nil {
		t.Fatalf("initialize nested project worktree: %v", runGitInErr)
	}

	project := filepath.Join(workspace, "sdk")

	mkdirErr := os.Mkdir(project, 0o770)
	if mkdirErr != nil {
		t.Fatalf("create nested SDK project: %v", mkdirErr)
	}

	path := filepath.Join(project, "snapcraft.yaml")

	writeFileErr := os.WriteFile(path, []byte("name: sdk\n"), 0o660)
	if writeFileErr != nil {
		t.Fatalf("write nested project manifest: %v", writeFileErr)
	}

	chmodErr := os.Chmod(path, 0o660)
	if chmodErr != nil {
		t.Fatalf("seed group restricted manifest mode: %v", chmodErr)
	}

	runGitInErr2 := runGitIn(t.Context(), workspace, "add", "sdk/snapcraft.yaml")
	if runGitInErr2 != nil {
		t.Fatalf("track nested project manifest: %v", runGitInErr2)
	}

	prepareSnapcraftDirectoryErr := prepareSnapcraftDirectory(t.Context(), project)
	if prepareSnapcraftDirectoryErr != nil {
		t.Fatalf("prepare nested Snapcraft project: %v", prepareSnapcraftDirectoryErr)
	}

	info, err := os.Stat(path)
	if err != nil {
		t.Fatalf("stat nested project file: %v", err)
	}

	if info.Mode().Perm() != 0o644 {
		t.Errorf("nested project permissions = %v, want 0644", info.Mode().Perm())
	}
}
