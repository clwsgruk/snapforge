package agent

import (
	"encoding/json"
	"errors"
	"os"
	"path/filepath"
	"strings"
	"syscall"
	"testing"
	"time"

	"github.com/clwsgruk/snapforge/internal/checkout"
	"github.com/clwsgruk/snapforge/internal/operation"
)

func testCheckout(t *testing.T) (string, string) {
	t.Helper()

	workspace := t.TempDir()
	for _, args := range [][]string{{"init", "--quiet"}, {"-c", "user.name=Fixture", "-c", "user.email=fixture@example.invalid", "commit", "--quiet", "--allow-empty", "-m", "fixture"}} {
		combinedOutputOutput, combinedOutputErr := checkout.Command(t.Context(), workspace, args...).CombinedOutput()
		if combinedOutputErr != nil {
			t.Fatalf("prepare fixture checkout: %v: %s", combinedOutputErr, combinedOutputOutput)
		}
	}

	combinedOutputOutput2, combinedOutputErr2 := checkout.Command(t.Context(), workspace, "remote", "add", "origin", "https://github.com/example/project.git").CombinedOutput()
	if combinedOutputErr2 != nil {
		t.Fatalf("bind fixture repository origin: %v: %s", combinedOutputErr2, combinedOutputOutput2)
	}

	sha, err := checkout.Command(t.Context(), workspace, "rev-parse", "HEAD").Output()
	if err != nil {
		t.Fatalf("read fixture HEAD: %v", err)
	}

	return workspace, strings.TrimSpace(string(sha))
}

func installFakeDocker(t *testing.T) {
	t.Helper()

	if os.Geteuid() == 0 {
		t.Skip("Docker production preflight intentionally rejects root")
	}

	program, err := os.ReadFile("testdata/docker")
	if err != nil {
		t.Fatalf("read fake Docker: %v", err)
	}

	bin := t.TempDir()

	writeFileErr := os.WriteFile(filepath.Join(bin, "docker"), program, 0o755)
	if writeFileErr != nil {
		t.Fatalf("install fake Docker: %v", writeFileErr)
	}

	t.Setenv("PATH", bin+string(os.PathListSeparator)+os.Getenv("PATH"))
	t.Setenv("DOCKER_HOST", "")
}

func TestDockerProtectsHostBoundaries(t *testing.T) {
	installFakeDocker(t)

	for _, test := range []struct {
		name         string
		wantErr      error
		wantPatch    bool
		wantAnyError bool
	}{
		{name: "no-change"},
		{name: "patch", wantPatch: true},
		{name: "fsmonitor", wantErr: errUnsupportedGitConfiguration},
		{name: "head", wantErr: errChangedGitMetadata},
		{name: "index", wantErr: errChangedGitMetadata},
		{name: "result-symlink", wantAnyError: true},
		{name: "output-symlinks", wantPatch: true},
	} {
		t.Run(test.name, func(t *testing.T) {
			input := boundaryRunInput(t)
			output := input.OutputDirectory
			marker := filepath.Join(t.TempDir(), "host-file")

			writeFileErr2 := os.WriteFile(marker, []byte("host data"), 0o600)
			if writeFileErr2 != nil {
				t.Fatalf("seed outside host file: %v", writeFileErr2)
			}

			t.Setenv("SNAPFORGE_TEST_MODE", test.name)
			t.Setenv("SNAPFORGE_TEST_MARKER", marker)

			result, err := (Docker{}).Run(t.Context(), input)

			if test.wantAnyError && err == nil {
				t.Fatal("Run() accepted unsafe provider result symlink")
			}

			if !test.wantAnyError && !errors.Is(err, test.wantErr) {
				t.Fatalf("Run() error = %v, want %v", err, test.wantErr)
			}

			contents, readErr := os.ReadFile(marker)
			if readErr != nil || string(contents) != "host data" {
				t.Fatalf("outside host file changed: %q, error %v", contents, readErr)
			}

			if test.wantErr != nil || test.wantAnyError {
				return
			}

			if !test.wantPatch && result.PatchPath != "" {
				t.Errorf("no-change patch path = %q, want empty", result.PatchPath)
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

			if test.wantPatch && result.PatchPath != filepath.Join(trustedOutput, "change.patch") {
				t.Fatalf("canonical patch path=%q", result.PatchPath)
			}

			if result.LogPath != filepath.Join(trustedOutput, "execution.log") {
				t.Fatalf("log path=%q", result.LogPath)
			}

			log, readErr := os.ReadFile(result.LogPath)
			if readErr != nil || string(log) != "trusted captured output\n" {
				t.Fatalf("trusted log=%q, error=%v", log, readErr)
			}

			if test.wantPatch {
				clean, _ := testCheckout(t)

				patchOutput, patchErr := checkout.Command(t.Context(), clean, "apply", result.PatchPath).CombinedOutput()
				if patchErr != nil {
					t.Fatalf("apply canonical patch: %v: %s", patchErr, patchOutput)
				}

				data, readErr := os.ReadFile(filepath.Join(clean, "new-file"))
				if readErr != nil {
					t.Fatalf("read patched file: %v", readErr)
				}

				if string(data) != "new content\n" {
					t.Errorf("patched file = %q, want new content newline", data)
				}
			}
		})
	}
}

func TestDockerRetryPreservesSuccessfulOutput(t *testing.T) {
	installFakeDocker(t)
	input := boundaryRunInput(t)
	t.Setenv("SNAPFORGE_TEST_MODE", "no-change")

	first, err := (Docker{}).Run(t.Context(), input)
	if err != nil {
		t.Fatalf("first attempt: %v", err)
	}

	second, err := (Docker{}).Run(t.Context(), input)
	if err != nil {
		t.Fatalf("retry: %v", err)
	}

	if second.LogPath == first.LogPath {
		t.Error("retry reused previous log path")
	}

	previous, err := os.ReadFile(first.LogPath)
	if err != nil {
		t.Fatalf("read previous attempt: %v", err)
	}

	if string(previous) != "trusted captured output\n" {
		t.Errorf("previous output = %q", previous)
	}
}

func TestDockerRetryPreservesInterruptedOutput(t *testing.T) {
	installFakeDocker(t)
	input := boundaryRunInput(t)
	t.Setenv("SNAPFORGE_TEST_MODE", "interrupted")

	_, err := (Docker{}).Run(t.Context(), input)
	if err == nil {
		t.Fatal("interrupted attempt succeeded")
	}

	t.Setenv("SNAPFORGE_TEST_MODE", "no-change")

	_, err = (Docker{}).Run(t.Context(), input)
	if err != nil {
		t.Fatalf("retry after interrupted output: %v", err)
	}

	attempts, err := os.ReadDir(input.OutputDirectory)
	if err != nil {
		t.Fatalf("read attempts: %v", err)
	}

	if len(attempts) != 2 {
		t.Fatalf("attempt count = %d, want 2", len(attempts))
	}

	foundInterrupted := false

	for _, attempt := range attempts {
		data, readErr := os.ReadFile(filepath.Join(input.OutputDirectory, attempt.Name(), "execution.log"))
		if readErr != nil {
			t.Fatalf("read attempt log: %v", readErr)
		}

		if string(data) == "interrupted attempt output\n" {
			foundInterrupted = true
		}
	}

	if !foundInterrupted {
		t.Error("retry lost interrupted attempt output")
	}
}

func boundaryRunInput(t *testing.T) RunInput {
	t.Helper()
	workspace, sha := testCheckout(t)

	directory := privateSandboxFixture(t)
	if _, err := PrepareCredential(directory, "synthetic-provider-key"); err != nil {
		t.Fatalf("prepare credential: %v", err)
	}

	profile, err := NewOpenCodeProfile("sha256:"+strings.Repeat("a", 64), directory, time.Minute)
	if err != nil {
		t.Fatalf("construct agent profile: %v", err)
	}

	return RunInput{
		Profile:   profile,
		Task:      Task{ExecutionID: "fixture", Purpose: Remediate, OutputContract: MaintenanceResultContract, Repository: "example/project", BaseSHA: sha},
		Workspace: workspace, OutputDirectory: t.TempDir(),
	}
}

func TestWorkspaceRejectsExecutableConfigurationBeforeHostGit(t *testing.T) {
	workspace, _ := testCheckout(t)
	marker := filepath.Join(t.TempDir(), "executed")

	combinedOutputOutput, combinedOutputErr := checkout.Command(t.Context(), workspace, "config", "core.fsmonitor", "touch "+marker).CombinedOutput()
	if combinedOutputErr != nil {
		t.Fatalf("seed malicious Git configuration: %v: %s", combinedOutputErr, combinedOutputOutput)
	}

	validateWorkspaceErr := ValidateWorkspace(t.Context(), workspace)
	if validateWorkspaceErr == nil {
		t.Fatal("ValidateWorkspace accepted executable fsmonitor configuration")
	}

	combinedOutputOutput2, combinedOutputErr2 := checkout.Command(t.Context(), workspace, "add", "--intent-to-add", "--all").CombinedOutput()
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

			_, providerResultErr := providerResult(directory, nil, Task{Purpose: Remediate, OutputContract: MaintenanceResultContract})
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

func TestDockerRejectsProviderKeyInCandidate(t *testing.T) {
	installFakeDocker(t)

	for _, mode := range []string{"key-in-patch", "key-in-invalid-result", "key-in-result"} {
		t.Run(mode, func(t *testing.T) {
			t.Setenv("SNAPFORGE_TEST_MODE", mode)
			input := boundaryRunInput(t)

			result, err := (Docker{}).Run(t.Context(), input)
			if !errors.Is(err, ErrProviderOutputCredential) || result.PatchPath != "" {
				t.Fatalf("result=%+v error=%v, wanted rejection before validation", result, err)
			}
		})
	}
}

func TestRepairCorrectsResultOnceWithSameCheckout(t *testing.T) {
	installFakeDocker(t)

	for _, mode := range []string{"correct-missing", "correct-malformed", "correct-schema", "persist-invalid"} {
		t.Run(mode, func(t *testing.T) {
			input := boundaryRunInput(t)
			input.EvidenceName, input.Iteration = "round-1", 1
			audit := &EvidenceRecorder{Directory: t.TempDir()}
			t.Setenv("SNAPFORGE_TEST_MODE", mode)

			result, err := (Docker{Evidence: audit}).Run(t.Context(), input)
			if mode == "persist-invalid" {
				if ResultDiagnostic(err) != "result.json contains an unexpected field" {
					t.Fatalf("unexpected diagnosis: %v", err)
				}
			} else if err != nil || result.PatchPath == "" || result.InputTokens != 6 || result.OutputTokens != 4 {
				t.Fatalf("correction lost edits or usage: %+v, %v", result, err)
			}

			if mode != "persist-invalid" {
				data, readErr := os.ReadFile(result.PatchPath)
				if readErr != nil || !strings.Contains(string(data), "+original edits\n") {
					t.Fatalf("original edits missing from patch: %v", readErr)
				}
			}

			dirs, err := os.ReadDir(input.OutputDirectory)
			if err != nil || len(dirs) != 2 || len(audit.Files) != 3 {
				t.Fatalf("unexpected invocation or evidence count: %d, %d, %v", len(dirs), len(audit.Files), err)
			}

			for i, ref := range audit.Files[1:] {
				raw, err := os.ReadFile(filepath.Join(audit.Directory, ref.Name))

				var session operation.AgentSession
				if err != nil || json.Unmarshal(raw, &session) != nil || strings.Contains(string(raw), "private fixture") {
					t.Fatal("invalid public correction evidence")
				}

				if i == 1 && mode != "persist-invalid" {
					if session.ValidatedFor != Remediate || session.Status != ResultCompleted || string(session.Answer) != string(result.publicAnswer) || len(session.Answer) == 0 || !ref.SafeContent(raw) {
						t.Fatalf("missing validated repair answer: %+v", session)
					}
				} else if session.ValidatedFor != "" || len(session.Answer) != 0 {
					t.Fatal("invalid repair answer marked as validated")
				}

				if i == 0 && (session.Status != "retried" || session.Result == "") {
					t.Fatalf("missing correction reason: %+v", session)
				}

				if i == 1 && mode == "persist-invalid" && (session.Status != "agent-result-contract" || session.Result != "result.json contains an unexpected field") {
					t.Fatalf("lost final reason: %+v", session)
				}
			}
		})
	}
}

func TestProviderRequiresExplicitContract(t *testing.T) {
	root := t.TempDir()
	if err := os.WriteFile(filepath.Join(root, "result.json"), []byte("{\"status\":\"completed\",\"summary\":\"done\"}"), 0o600); err != nil {
		t.Fatal(err)
	}

	for _, contract := range []string{"", "maintenance-agent-result-v3"} {
		_, err := providerResult(root, nil, Task{Purpose: Remediate, OutputContract: contract})
		if !errors.Is(err, errUnsupportedContract) {
			t.Fatalf("unsupported contract %q: %v", contract, err)
		}
	}
}
