package runner

import (
	"errors"
	"os"
	"os/exec"
	"path/filepath"
	"strings"
	"syscall"
	"testing"

	"github.com/clwsgruk/snapforge/internal/agent"
)

func TestCommandLogRejectsSymlinksAndFIFOsWithoutChangingTargets(t *testing.T) {
	for _, tc := range []struct {
		name            string
		wantError       error
		wantErrorSuffix string
	}{
		{name: "symlink", wantErrorSuffix: ": path escapes from parent"},
		{name: "fifo", wantError: syscall.ENXIO},
		{name: "directory-symlink", wantError: errSymlinkLogDirectory},
	} {
		t.Run(tc.name, func(t *testing.T) {
			root := t.TempDir()
			outside := t.TempDir()
			target := filepath.Join(outside, "validation.log")

			writeFileErr := os.WriteFile(target, []byte("preserve"), 0o600)
			if writeFileErr != nil {
				t.Fatalf("seed outside file: %v", writeFileErr)
			}

			log := filepath.Join(root, "validation.log")

			var err error

			switch tc.name {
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
			if tc.wantErrorSuffix != "" {
				if _, ok := errors.AsType[*os.PathError](runErr); !ok {
					t.Errorf("local command error = %v, want confined path error", runErr)
				}

				if runErr == nil || !strings.HasSuffix(runErr.Error(), tc.wantErrorSuffix) {
					t.Errorf("local command error = %v, want suffix %q", runErr, tc.wantErrorSuffix)
				}
			} else if !errors.Is(runErr, tc.wantError) {
				t.Errorf("local command error = %v, want %v", runErr, tc.wantError)
			}

			data, err := os.ReadFile(target)
			if err != nil {
				t.Fatalf("read outside target: %v", err)
			}

			if string(data) != "preserve" {
				t.Errorf("outside target = %q, want preserve", data)
			}
		})
	}
}

func TestPrepareWorkspaceRejectsInjectedGitBeforeFetch(t *testing.T) {
	workspace := newRunnerCheckout(t)

	marker := filepath.Join(t.TempDir(), "fsmonitor-executed")
	t.Setenv("SNAPFORGE_TEST_FSMONITOR_MARKER", marker)

	probe := filepath.Join(t.TempDir(), "fsmonitor-probe")
	if err := os.WriteFile(probe, []byte("#!/bin/sh\nprintf executed > \"$SNAPFORGE_TEST_FSMONITOR_MARKER\"\nexit 99\n"), 0o755); err != nil {
		t.Fatalf("install filesystem monitor probe: %v", err)
	}

	command := exec.CommandContext(t.Context(), "git", "-C", workspace, "config", "core.fsmonitor", probe)
	command.Env = agent.GitEnvironment()

	combinedOutputOutput, combinedOutputErr := command.CombinedOutput()
	if combinedOutputErr != nil {
		t.Fatalf("inject unsafe Git configuration: %v: %s", combinedOutputErr, combinedOutputOutput)
	}

	prepareWorkspaceErr := prepareWorkspace(t.Context(), agent.Task{Repository: "example/project", BaseSHA: "0123456789012345678901234567890123456789"}, workspace)
	if prepareWorkspaceErr == nil || prepareWorkspaceErr.Error() != `agent checkout contains unsupported Git configuration "core.fsmonitor"` {
		t.Errorf("prepareWorkspace() error = %v, want unsupported core.fsmonitor configuration", prepareWorkspaceErr)
	}

	if _, err := os.Stat(marker); !errors.Is(err, os.ErrNotExist) {
		t.Errorf("prepareWorkspace executed filesystem monitor probe: %v", err)
	}
}

func TestPrepareWorkspaceRejectsInjectedRemoteHelper(t *testing.T) {
	workspace := newRunnerCheckout(t)

	command := exec.CommandContext(t.Context(), "git", "-C", workspace, "config", "remote.origin.url", "safetyprobe::unused")
	command.Env = agent.GitEnvironment()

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
	if prepareWorkspaceErr == nil || prepareWorkspaceErr.Error() != `agent checkout contains unsupported Git configuration "remote.origin.url"` {
		t.Errorf("prepareWorkspace() error = %v, want unsupported remote.origin.url configuration", prepareWorkspaceErr)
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
	if !errors.Is(normalizeGitWorktreeModesErr, errNonRegularValidationFile) {
		t.Errorf("normalizeGitWorktreeModes() error = %v, want non-regular file", normalizeGitWorktreeModesErr)
	}

	info, err := os.Stat(outside)
	if err != nil {
		t.Fatalf("stat outside file: %v", err)
	}

	if info.Mode().Perm() != 0o600 {
		t.Errorf("outside file mode = %v, want 0600", info.Mode().Perm())
	}
}

func TestSnapcraftAllowsOnlyHarnessValidationArguments(t *testing.T) {
	root := t.TempDir()

	handler := &server{root: root}

	for _, test := range []struct {
		name      string
		arguments []string
		allowed   bool
	}{
		{name: "native pack", arguments: []string{"pack", "--use-lxd", "--output", ".snapforge-validation-123.snap"}, allowed: true},
		{name: "managed clean", arguments: []string{"clean", "--use-lxd"}, allowed: true},
		{name: "declared tests", arguments: []string{"test"}, allowed: true},
		{name: "destructive mode", arguments: []string{"pack", "--destructive-mode"}},
		{name: "absolute output", arguments: []string{"pack", "--use-lxd", "--output", "/tmp/outside.snap"}},
		{name: "traversing output", arguments: []string{"pack", "--use-lxd", "--output", "../.snapforge-validation-123.snap"}},
		{name: "login command", arguments: []string{"login"}},
	} {
		t.Run(test.name, func(t *testing.T) {
			command := Command{Name: "snapcraft", Arguments: test.arguments, Directory: root, LogPath: filepath.Join(root, "log")}
			if actual := handler.validationCommandAllowed(command); actual != test.allowed {
				t.Errorf("validationCommandAllowed(%q) = %v, want %v", test.arguments, actual, test.allowed)
			}
		})
	}
}

func newRunnerCheckout(t *testing.T) string {
	t.Helper()

	workspace := t.TempDir()
	if err := runGitIn(t.Context(), workspace, "init", "--quiet"); err != nil {
		t.Fatalf("initialize fixture Git repository: %v", err)
	}

	if err := runGitIn(t.Context(), workspace, "config", "remote.origin.url", "https://github.com/example/project.git"); err != nil {
		t.Fatalf("configure safe fixture origin: %v", err)
	}

	if err := agent.ValidateRepository(t.Context(), workspace, "example/project"); err != nil {
		t.Fatalf("validate clean fixture before injection: %v", err)
	}

	return workspace
}
