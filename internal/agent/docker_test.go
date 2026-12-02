package agent

import (
	"errors"
	"os"
	"path/filepath"
	"slices"
	"strings"
	"testing"
)

func TestWorkspaceGitEnvironmentTrustsOnlyMountedWorkspace(t *testing.T) {
	environment := workspaceGitEnvironment()
	if !slices.Contains(environment, "GIT_CONFIG_VALUE_0=/workspace") {
		t.Fatalf("workspace Git environment = %q, want exact /workspace safe.directory", environment)
	}

	if slices.Contains(environment, "GIT_CONFIG_VALUE_0=*") {
		t.Fatalf("workspace Git environment = %q, must not trust every directory", environment)
	}
}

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

	credential := filepath.Join(t.TempDir(), "openrouter")
	if err := os.WriteFile(credential, []byte("provider-key"), 0o600); err != nil {
		t.Fatalf("seed provider credential: %v", err)
	}

	input := boundaryRunInput(t)
	input.Profile.Credentials = []CredentialMount{{Source: credential, Target: "/run/agent-credentials/test-fixture"}}

	arguments, err := containerArguments(input.Profile, input.Task.Purpose, input.Workspace, input.OutputDirectory, t.TempDir(), "sandbox-test")
	if err != nil {
		t.Fatalf("construct sandbox arguments: %v", err)
	}

	joined := strings.Join(arguments, "\x00")
	for _, forbidden := range []string{runner, "ACTIONS_RUNTIME_TOKEN", "GITHUB_TOKEN", "SNAPFORGE_OPENROUTER_SECRET", "docker.sock"} {
		if strings.Contains(joined, forbidden) {
			t.Fatalf("sandbox arguments expose %q: %q", forbidden, joined)
		}
	}

	for _, argument := range []string{
		"--pull=never", "--read-only", "--cap-drop=all", "--security-opt=no-new-privileges", dockerUser(),
		"type=bind,src=" + input.Workspace + ",dst=/workspace",
		"type=bind,src=" + filepath.Join(input.Workspace, ".git") + ",dst=/workspace/.git,readonly",
		"type=bind,src=" + credential + ",dst=/run/agent-credentials/test-fixture,readonly",
	} {
		if !slices.Contains(arguments, argument) {
			t.Errorf("agent arguments omit %q", argument)
		}
	}

	classification, err := containerArguments(input.Profile, Classify, input.Workspace, input.OutputDirectory, t.TempDir(), "classification-test")
	if err != nil || !slices.Contains(classification, "type=bind,src="+input.Workspace+",dst=/workspace,readonly") {
		t.Fatalf("classification requires a read-only workspace: %v (%v)", classification, err)
	}

	if _, err := (Docker{}).Run(t.Context(), input); err != nil {
		t.Fatalf("run credential isolation probe: %v", err)
	}
}

func TestDockerRejectsUnisolatedNetworks(t *testing.T) {
	installFakeDocker(t)
	t.Setenv("SNAPFORGE_TEST_NETWORK_SHAPE", "bridge true false nat")

	_, err := (Docker{}).Run(t.Context(), boundaryRunInput(t))
	if !errors.Is(err, errIsolatedNetwork) {
		t.Fatalf("Run() error = %v, want unisolated network refusal", err)
	}
}
