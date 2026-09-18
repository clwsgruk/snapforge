package agent

import (
	"slices"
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
