package agent

import (
	"os"
	"path/filepath"
	"strings"
	"syscall"
	"testing"
	"time"
)

func testCheckout(t *testing.T) (string, string) {
	t.Helper()

	workspace := t.TempDir()
	for _, args := range [][]string{{"init", "--quiet"}, {"-c", "user.name=Fixture", "-c", "user.email=fixture@example.invalid", "commit", "--quiet", "--allow-empty", "-m", "fixture"}} {
		combinedOutputOutput, combinedOutputErr := workspaceGitCommand(t.Context(), workspace, args...).CombinedOutput()
		if combinedOutputErr != nil {
			t.Fatalf("prepare fixture checkout: %v: %s", combinedOutputErr, combinedOutputOutput)
		}
	}

	combinedOutputOutput2, combinedOutputErr2 := workspaceGitCommand(t.Context(), workspace, "remote", "add", "origin", "https://github.com/example/project.git").CombinedOutput()
	if combinedOutputErr2 != nil {
		t.Fatalf("bind fixture repository origin: %v: %s", combinedOutputErr2, combinedOutputOutput2)
	}

	sha, err := workspaceGitCommand(t.Context(), workspace, "rev-parse", "HEAD").Output()
	if err != nil {
		t.Fatalf("read fixture HEAD: %v", err)
	}

	return workspace, strings.TrimSpace(string(sha))
}

func TestPodmanProtectsHostBoundaries(t *testing.T) {
	if os.Geteuid() == 0 {
		t.Skip("Podman production preflight intentionally rejects root")
	}

	program, err := os.ReadFile("testdata/podman")
	if err != nil {
		t.Fatalf("read fake Podman: %v", err)
	}

	bin := t.TempDir()

	writeFileErr := os.WriteFile(filepath.Join(bin, "podman"), program, 0o755)
	if writeFileErr != nil {
		t.Fatalf("install fake Podman: %v", writeFileErr)
	}

	t.Setenv("PATH", bin+string(os.PathListSeparator)+os.Getenv("PATH"))
	t.Setenv("DOCKER_HOST", "")

	for _, mode := range []string{"no-change", "patch", "fsmonitor", "head", "index", "result-symlink", "output-symlinks", "interrupted"} {
		t.Run(mode, func(t *testing.T) {
			workspace, sha := testCheckout(t)
			output := t.TempDir()
			marker := filepath.Join(t.TempDir(), "host-file")

			writeFileErr2 := os.WriteFile(marker, []byte("host data"), 0o600)
			if writeFileErr2 != nil {
				t.Fatalf("seed outside host file: %v", writeFileErr2)
			}

			t.Setenv("SNAPFORGE_TEST_MODE", mode)
			t.Setenv("SNAPFORGE_TEST_MARKER", marker)

			input := RunInput{
				Profile: Profile{Name: "fixture", Image: "fixture@sha256:test", Command: []string{"fixture"}, Capabilities: []Purpose{Remediate}, Network: "fixture", CPUs: "1", Memory: "1g", PIDs: 32, Timeout: time.Minute},
				Task:    Task{ExecutionID: "fixture", Purpose: Remediate, Repository: "example/project", BaseSHA: sha}, Workspace: workspace, OutputDirectory: output,
			}
			result, err := (Podman{}).Run(t.Context(), input)

			wantError := mode == "fsmonitor" || mode == "head" || mode == "index" || mode == "result-symlink" || mode == "interrupted"
			if (err != nil) != wantError {
				t.Fatalf("Run() error=%v; wantError=%t", err, wantError)
			}

			contents, readErr := os.ReadFile(marker)
			if readErr != nil || string(contents) != "host data" {
				t.Fatalf("outside host file changed: %q, error %v", contents, readErr)
			}

			if wantError {
				if mode == "interrupted" {
					t.Setenv("SNAPFORGE_TEST_MODE", "no-change")

					_, runErr := (Podman{}).Run(t.Context(), input)
					if runErr != nil {
						t.Fatalf("retry after interrupted output failed: %v", runErr)
					}

					attempts, err := os.ReadDir(output)
					if err != nil || len(attempts) != 2 {
						t.Fatalf("retry outputs=%v; error=%v; want two preserved attempt directories", attempts, err)
					}
				}

				return
			}

			if mode == "no-change" && result.PatchPath != "" {
				t.Fatalf("no-change result retained provider patch path: %q", result.PatchPath)
			}

			trustedOutput := filepath.Dir(result.LogPath)

			info, statErr := os.Stat(trustedOutput)
			if statErr != nil || info.Mode()&os.ModeSetgid == 0 {
				t.Fatalf("trusted output must retain the shared group for new artifacts: info=%v, error=%v", info, statErr)
			}

			for _, path := range []string{result.LogPath, result.PatchPath} {
				if path == "" {
					continue
				}

				fileInfo, err := os.Stat(path)
				if err != nil {
					t.Fatalf("stat artifact: %v", err)
				}

				if fileInfo.Sys().(*syscall.Stat_t).Gid != info.Sys().(*syscall.Stat_t).Gid || fileInfo.Mode().Perm()&0o040 == 0 {
					t.Fatalf("artifact %q must be readable by its output directory's shared group", path)
				}
			}

			if filepath.Dir(trustedOutput) != output || !strings.HasPrefix(filepath.Base(trustedOutput), "attempt-") {
				t.Fatalf("trusted attempt directory=%q; expected a private child of %q", trustedOutput, output)
			}

			if mode != "no-change" && result.PatchPath != filepath.Join(trustedOutput, "change.patch") {
				t.Fatalf("canonical patch path=%q", result.PatchPath)
			}

			if result.LogPath != filepath.Join(trustedOutput, "execution.log") {
				t.Fatalf("log path=%q", result.LogPath)
			}

			log, readErr := os.ReadFile(result.LogPath)
			if readErr != nil || string(log) != "trusted captured output\n" {
				t.Fatalf("trusted log=%q, error=%v", log, readErr)
			}

			if mode == "no-change" {
				// A previous attempt may have left complete or partial host outputs.
				// A repeat must use a fresh private directory, never truncate them.
				retried, retryErr := (Podman{}).Run(t.Context(), input)
				if retryErr != nil || retried.LogPath == result.LogPath {
					t.Fatalf("retry did not allocate fresh trusted output: result=%+v; error=%v", retried, retryErr)
				}

				previous, previousErr := os.ReadFile(result.LogPath)
				if previousErr != nil || string(previous) != string(log) {
					t.Fatalf("retry changed previous attempt output: %q; error=%v", previous, previousErr)
				}
			}
		})
	}
}

func TestWorkspaceRejectsExecutableConfigurationBeforeHostGit(t *testing.T) {
	workspace, _ := testCheckout(t)
	marker := filepath.Join(t.TempDir(), "executed")

	combinedOutputOutput, combinedOutputErr := workspaceGitCommand(t.Context(), workspace, "config", "core.fsmonitor", "touch "+marker).CombinedOutput()
	if combinedOutputErr != nil {
		t.Fatalf("seed malicious Git configuration: %v: %s", combinedOutputErr, combinedOutputOutput)
	}

	validateWorkspaceErr := ValidateWorkspace(t.Context(), workspace)
	if validateWorkspaceErr == nil {
		t.Fatal("ValidateWorkspace accepted executable fsmonitor configuration")
	}

	combinedOutputOutput2, combinedOutputErr2 := workspaceGitCommand(t.Context(), workspace, "add", "--intent-to-add", "--all").CombinedOutput()
	if combinedOutputErr2 != nil {
		t.Fatalf("run host Git with explicit helper disablement: %v: %s", combinedOutputErr2, combinedOutputOutput2)
	}

	_, statErr := os.Stat(marker)
	if !os.IsNotExist(statErr) {
		t.Fatalf("host Git executed malicious fsmonitor: %v", statErr)
	}
}

func TestProviderResultRejectsUnsafeAndOversizedFiles(t *testing.T) {
	for _, kind := range []string{"symlink", "fifo", "oversized"} {
		t.Run(kind, func(t *testing.T) {
			directory := t.TempDir()
			path := filepath.Join(directory, "result.json")

			var err error

			switch kind {
			case "symlink":
				err = os.Symlink("/proc/self/environ", path)
			case "fifo":
				err = syscall.Mkfifo(path, 0o600)
			case "oversized":
				err = os.WriteFile(path, make([]byte, (1<<20)+1), 0o600)
			}

			if err != nil {
				t.Fatalf("create unsafe result fixture: %v", err)
			}

			_, providerResultErr := providerResult(directory)
			if providerResultErr == nil {
				t.Fatal("providerResult accepted unsafe file")
			}
		})
	}
}

func TestCreateOutputDoesNotFollowExistingSymlinks(t *testing.T) {
	directory := t.TempDir()
	outside := filepath.Join(t.TempDir(), "host-file")

	writeFileErr := os.WriteFile(outside, []byte("preserve"), 0o600)
	if writeFileErr != nil {
		t.Fatalf("seed outside file: %v", writeFileErr)
	}

	symlinkErr := os.Symlink(outside, filepath.Join(directory, "change.patch"))
	if symlinkErr != nil {
		t.Fatalf("create output symlink: %v", symlinkErr)
	}

	createOutputFile, createOutputErr := createOutput(directory, "change.patch")
	if createOutputErr == nil {
		_ = createOutputFile.Close() // Close unexpected success before failing the test.

		t.Fatal("createOutput followed an existing symlink")
	}

	data, err := os.ReadFile(outside)
	if err != nil || string(data) != "preserve" {
		t.Fatalf("outside file changed: %q; error=%v", data, err)
	}
}
