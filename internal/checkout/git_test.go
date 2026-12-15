package checkout

import (
	"os"
	"path/filepath"
	"slices"
	"strings"
	"testing"
)

func TestWorkspaceGitCommandTrustsOnlyJobDirectory(t *testing.T) {
	workspace := t.TempDir()
	command := Command(t.Context(), workspace, "status", "--porcelain")

	wantConfig := "safe.directory=" + workspace
	if command.Dir != workspace || !slices.Contains(command.Args, wantConfig) {
		t.Fatalf("workspace Git command directory = %q, arguments = %q; want directory %q and %q", command.Dir, command.Args, workspace, wantConfig)
	}
}

func TestGitEnvironmentRemovesInheritedOverrides(t *testing.T) {
	t.Setenv("GIT_SSH_COMMAND", "untrusted-command")
	t.Setenv("GIT_CONFIG_GLOBAL", "/untrusted/config")
	t.Setenv("GIT_ALLOW_PROTOCOL", "file:ext")
	t.Setenv("SNAPFORGE_ADMISSION_TOKEN", "synthetic")
	t.Setenv("GITHUB_TOKEN", "synthetic")
	t.Setenv("OPENROUTER_API_KEY", "synthetic")
	dir := t.TempDir()
	t.Setenv("PATH", dir)

	if err := os.WriteFile(filepath.Join(dir, "git"), []byte("#!/bin/sh\nexec /usr/bin/env\n"), 0o700); err != nil {
		t.Fatal(err)
	}

	output, err := Run(t.Context(), dir, "status")
	if err != nil {
		t.Fatal(err)
	}

	if strings.Contains(output, "synthetic") {
		t.Fatal("inherited credential reached Git")
	}

	values := map[string]string{}

	for entry := range strings.SplitSeq(output, "\n") {
		key, value, _ := strings.Cut(entry, "=")
		values[key] = value
	}

	if _, exists := values["GIT_SSH_COMMAND"]; exists {
		t.Fatal("GitEnvironment retained an executable inherited override")
	}

	for key, expected := range map[string]string{
		"GIT_CONFIG_NOSYSTEM":    "1",
		"GIT_CONFIG_GLOBAL":      "/dev/null",
		"GIT_TERMINAL_PROMPT":    "0",
		"GIT_NO_REPLACE_OBJECTS": "1",
		"GIT_ALLOW_PROTOCOL":     "https",
		"PATH":                   dir, "HOME": "/dev/null",
	} {
		if actual := values[key]; actual != expected {
			t.Fatalf("GitEnvironment %s=%q; want=%q", key, actual, expected)
		}
	}
}
