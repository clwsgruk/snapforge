package runner

import (
	"os"
	"os/exec"
	"path/filepath"
	"syscall"
	"testing"

	"github.com/clwsgruk/snapforge/internal/agent"
)

func TestCommandLogRejectsSymlinksAndFIFOsWithoutChangingTargets(t *testing.T) {
	for _, kind := range []string{"symlink", "fifo", "directory-symlink"} {
		t.Run(kind, func(t *testing.T) {
			root := t.TempDir()
			outside := t.TempDir()
			target := filepath.Join(outside, "validation.log")

			writeFileErr := os.WriteFile(target, []byte("preserve"), 0o600)
			if writeFileErr != nil {
				t.Fatalf("seed outside file: %v", writeFileErr)
			}

			log := filepath.Join(root, "validation.log")

			var err error

			switch kind {
			case "symlink":
				err = os.Symlink(target, log)
			case "fifo":
				err = syscall.Mkfifo(log, 0o600)
			case "directory-symlink":
				err = os.Symlink(outside, filepath.Join(root, "escape"))
				log = filepath.Join(root, "escape", "validation.log")
			}

			if err != nil {
				t.Fatalf("create unsafe log: %v", err)
			}

			command := Command{Name: "snapcraft", Arguments: []string{"test"}, Directory: root, LogPath: log}
			if (&server{root: root}).validationCommandAllowed(command) {
				t.Fatal("runner accepted unsafe log path")
			}

			_, _, runErr := (localCommands{}).Run(t.Context(), command)
			if runErr == nil {
				t.Fatal("local command accepted unsafe log path")
			}

			data, err := os.ReadFile(target)
			if err != nil || string(data) != "preserve" {
				t.Fatalf("outside target changed: %q; error=%v", data, err)
			}
		})
	}
}

func TestPrepareWorkspaceRejectsInjectedGitBeforeFetch(t *testing.T) {
	workspace := t.TempDir()

	runGitInErr := runGitIn(t.Context(), workspace, "init", "--quiet")
	if runGitInErr != nil {
		t.Fatalf("initialize fixture Git repository: %v", runGitInErr)
	}

	command := exec.CommandContext(t.Context(), "git", "-C", workspace, "config", "core.fsmonitor", "exit 99")

	combinedOutputOutput, combinedOutputErr := command.CombinedOutput()
	if combinedOutputErr != nil {
		t.Fatalf("inject unsafe Git configuration: %v: %s", combinedOutputErr, combinedOutputOutput)
	}

	prepareWorkspaceErr := prepareWorkspace(t.Context(), agent.Task{Repository: "example/project", BaseSHA: "fixture"}, workspace)
	if prepareWorkspaceErr == nil {
		t.Fatal("prepareWorkspace accepted unsafe metadata before host fetch")
	}
}

func TestPrepareWorkspaceRejectsInjectedRemoteHelper(t *testing.T) {
	workspace := t.TempDir()

	runGitInErr := runGitIn(t.Context(), workspace, "init", "--quiet")
	if runGitInErr != nil {
		t.Fatalf("initialize fixture Git repository: %v", runGitInErr)
	}

	command := exec.CommandContext(t.Context(), "git", "-C", workspace, "config", "remote.origin.url", "safetyprobe::unused")

	combinedOutputOutput, combinedOutputErr := command.CombinedOutput()
	if combinedOutputErr != nil {
		t.Fatalf("inject remote helper URL: %v: %s", combinedOutputErr, combinedOutputOutput)
	}

	bin := t.TempDir()
	marker := filepath.Join(t.TempDir(), "helper-executed")
	t.Setenv("SNAPFORGE_TEST_HELPER_MARKER", marker)
	t.Setenv("PATH", bin+string(os.PathListSeparator)+os.Getenv("PATH"))

	writeFileErr := os.WriteFile(filepath.Join(bin, "git-remote-safetyprobe"), []byte("#!/bin/sh\nprintf 'executed' > \"$SNAPFORGE_TEST_HELPER_MARKER\"\nexit 1\n"), 0o755)
	if writeFileErr != nil {
		t.Fatalf("install local remote-helper probe: %v", writeFileErr)
	}

	prepareWorkspaceErr := prepareWorkspace(t.Context(), agent.Task{Repository: "example/project", BaseSHA: "0123456789012345678901234567890123456789"}, workspace)
	if prepareWorkspaceErr == nil {
		t.Fatal("prepareWorkspace accepted an injected remote helper")
	}

	_, statErr := os.Stat(marker)
	if !os.IsNotExist(statErr) {
		t.Fatalf("prepareWorkspace executed a host remote helper from cached configuration: %v", statErr)
	}
}

func TestNormalizeGitModesRejectsTrackedSymlinkReplacement(t *testing.T) {
	workspace := t.TempDir()

	runGitInErr := runGitIn(t.Context(), workspace, "init", "--quiet")
	if runGitInErr != nil {
		t.Fatalf("initialize fixture Git repository: %v", runGitInErr)
	}

	tracked := filepath.Join(workspace, "tracked")

	writeFileErr := os.WriteFile(tracked, []byte("fixture"), 0o644)
	if writeFileErr != nil {
		t.Fatalf("write tracked fixture: %v", writeFileErr)
	}

	runGitInErr2 := runGitIn(t.Context(), workspace, "add", "tracked")
	if runGitInErr2 != nil {
		t.Fatalf("index tracked fixture: %v", runGitInErr2)
	}

	removeErr := os.Remove(tracked)
	if removeErr != nil {
		t.Fatalf("replace tracked fixture: %v", removeErr)
	}

	outside := filepath.Join(t.TempDir(), "private")

	writeFileErr2 := os.WriteFile(outside, []byte("private"), 0o600)
	if writeFileErr2 != nil {
		t.Fatalf("write outside private file: %v", writeFileErr2)
	}

	symlinkErr := os.Symlink(outside, tracked)
	if symlinkErr != nil {
		t.Fatalf("replace tracked file with symlink: %v", symlinkErr)
	}

	normalizeGitWorktreeModesErr := normalizeGitWorktreeModes(t.Context(), workspace)
	if normalizeGitWorktreeModesErr == nil {
		t.Fatal("normalizeGitWorktreeModes followed an agent symlink")
	}

	info, err := os.Stat(outside)
	if err != nil || info.Mode().Perm() != 0o600 {
		t.Fatalf("outside file permissions changed; info=%v, error=%v", info, err)
	}
}

func TestSnapcraftAllowsOnlyHarnessValidationArguments(t *testing.T) {
	root := t.TempDir()

	handler := &server{root: root}
	for _, test := range []struct {
		arguments []string
		allowed   bool
	}{
		{arguments: []string{"pack", "--use-lxd", "--output", ".snapforge-validation-123.snap"}, allowed: true},
		{arguments: []string{"clean", "--use-lxd"}, allowed: true},
		{arguments: []string{"test"}, allowed: true},
		{arguments: []string{"pack", "--destructive-mode"}},
		{arguments: []string{"pack", "--use-lxd", "--output", "/tmp/outside.snap"}},
		{arguments: []string{"pack", "--use-lxd", "--output", "../.snapforge-validation-123.snap"}},
		{arguments: []string{"login"}},
	} {
		command := Command{Name: "snapcraft", Arguments: test.arguments, Directory: root, LogPath: filepath.Join(root, "log")}
		if actual := handler.validationCommandAllowed(command); actual != test.allowed {
			t.Fatalf("command %v allowed=%t; want=%t", test.arguments, actual, test.allowed)
		}
	}
}
