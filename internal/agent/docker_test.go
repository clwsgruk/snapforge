package agent

import (
	"os"
	"path/filepath"
	"slices"
	"strings"
	"testing"
)

func TestWorkspaceGitCommandTrustsOnlyJobDirectory(t *testing.T) {
	workspace := t.TempDir()
	command := workspaceGitCommand(t.Context(), workspace, "status", "--porcelain")

	wantConfig := "safe.directory=" + workspace
	if command.Dir != workspace || !slices.Contains(command.Args, wantConfig) {
		t.Fatalf("workspace Git command directory = %q, arguments = %q; want directory %q and %q", command.Dir, command.Args, workspace, wantConfig)
	}
}

func TestDockerDoesNotExposeActionsCredentialsOrRunnerFiles(t *testing.T) {
	installFakeDocker(t)
	t.Setenv("SNAPFORGE_TEST_MODE", "no-change")
	t.Setenv("ACTIONS_RUNTIME_TOKEN", "runtime-token-that-must-not-cross")
	t.Setenv("GITHUB_TOKEN", "github-token-that-must-not-cross")
	t.Setenv("SNAPFORGE_OPENROUTER_SECRET", "provider-secret-that-must-not-cross")
	t.Setenv("DOCKER_HOST", "tcp://example.invalid:2376")
	t.Setenv("DOCKER_CONTEXT", "remote")
	t.Setenv("DOCKER_CONFIG", "/untrusted/client-config")

	runner := t.TempDir()
	for _, name := range []string{"runner-worker", "docker.sock"} {
		if err := os.WriteFile(filepath.Join(runner, name), []byte("secret runner state"), 0o600); err != nil {
			t.Fatalf("seed runner file: %v", err)
		}
	}

	t.Setenv("RUNNER_TEMP", runner)
	t.Setenv("RUNNER_TOOL_CACHE", runner)

	input := boundaryRunInput(t)

	arguments, err := containerArguments(input.Profile, input.Task.Purpose, input.Workspace, t.TempDir(), "sandbox-test")
	if err != nil {
		t.Fatalf("construct sandbox arguments: %v", err)
	}

	joined := strings.Join(arguments, "\x00")
	for _, forbidden := range []string{runner, "ACTIONS_RUNTIME_TOKEN", "GITHUB_TOKEN", "SNAPFORGE_OPENROUTER_SECRET", "docker.sock", "GIT_CONFIG_VALUE_0=*"} {
		if strings.Contains(joined, forbidden) {
			t.Fatalf("sandbox arguments expose %q: %q", forbidden, joined)
		}
	}

	for _, argument := range []string{
		"--pull=never", "--read-only", "--cap-drop=all", "--security-opt=no-new-privileges", dockerUser(),
		"type=bind,src=" + input.Workspace + ",dst=/workspace",
		"type=bind,src=" + filepath.Join(input.Workspace, ".git") + ",dst=/workspace/.git,readonly",
		"type=bind,src=" + input.Profile.credentialPath + ",dst=/run/agent-credentials/openrouter,readonly",
		agentJobLabel + "=" + agentJobIdentity(filepath.Dir(input.Profile.credentialPath)),
		"OPENCODE_DISABLE_MODELS_FETCH=1",
		"GIT_CONFIG_VALUE_0=/workspace",
	} {
		if !slices.Contains(arguments, argument) {
			t.Errorf("agent arguments omit %q", argument)
		}
	}

	for flag, want := range map[string]string{"--cpus": "4", "--memory": "8g", "--pids-limit": "512"} {
		i := slices.Index(arguments, flag)
		if i < 0 || i+1 >= len(arguments) || arguments[i+1] != want {
			t.Errorf("agent arguments must include %s %s", flag, want)
		}
	}

	if !slices.Equal(arguments[len(arguments)-2:], []string{input.Profile.image, openCodeEntrypoint}) {
		t.Fatalf("unexpected OpenCode invocation: %q", arguments)
	}

	classification, err := containerArguments(input.Profile, Classify, input.Workspace, t.TempDir(), "classification-test")
	if err != nil {
		t.Fatalf("construct classification arguments: %v", err)
	}

	if !slices.Contains(classification, "type=bind,src="+input.Workspace+",dst=/workspace,readonly") ||
		!slices.Contains(classification, "--pull=never") || !slices.Equal(classification[len(classification)-2:], []string{input.Profile.image, openCodeEntrypoint}) {
		t.Fatalf("unexpected classification workspace or local image invocation: %q", classification)
	}

	if _, err := (Docker{}).Run(t.Context(), input); err != nil {
		t.Fatalf("run credential isolation probe: %v", err)
	}
}
