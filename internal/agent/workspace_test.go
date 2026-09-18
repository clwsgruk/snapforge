package agent

import (
	"errors"
	"strings"
	"testing"
)

func TestGitEnvironmentRemovesInheritedOverrides(t *testing.T) {
	t.Setenv("GIT_SSH_COMMAND", "untrusted-command")
	t.Setenv("GIT_CONFIG_GLOBAL", "/untrusted/config")
	t.Setenv("GIT_ALLOW_PROTOCOL", "file:ext")
	t.Setenv("SNAPFORGE_TEST_PRESERVED", "present")

	values := map[string]string{}

	for _, entry := range GitEnvironment() {
		key, value, _ := strings.Cut(entry, "=")
		values[key] = value
	}

	if _, exists := values["GIT_SSH_COMMAND"]; exists {
		t.Fatal("GitEnvironment retained an executable inherited override")
	}

	for key, expected := range map[string]string{
		"GIT_CONFIG_NOSYSTEM":      "1",
		"GIT_CONFIG_GLOBAL":        "/dev/null",
		"GIT_TERMINAL_PROMPT":      "0",
		"GIT_NO_REPLACE_OBJECTS":   "1",
		"GIT_ALLOW_PROTOCOL":       "https",
		"SNAPFORGE_TEST_PRESERVED": "present",
	} {
		if actual := values[key]; actual != expected {
			t.Fatalf("GitEnvironment %s=%q; want=%q", key, actual, expected)
		}
	}
}

func TestValidateRepositoryRejectsUnsafeConfigValuesAndWrongOrigin(t *testing.T) {
	for _, test := range []struct {
		name  string
		key   string
		value string
	}{
		{name: "remote helper", key: "remote.origin.url", value: "safetyprobe::unused"},
		{name: "ext helper", key: "remote.origin.url", value: "ext::sh -c true"},
		{name: "file transport", key: "remote.origin.url", value: "file:///tmp/other-repository"},
		{name: "SSH transport", key: "remote.origin.url", value: "git@github.com:example/project.git"},
		{name: "wrong origin", key: "remote.origin.url", value: "https://github.com/example/another-project.git"},
		{name: "URL credentials", key: "remote.origin.url", value: "https://secret@github.com/example/project.git"},
		{name: "URL fragment", key: "remote.origin.url", value: "https://github.com/example/project.git#fragment"},
		{name: "bare checkout", key: "core.bare", value: "true"},
		{name: "format version", key: "core.repositoryformatversion", value: "999"},
		{name: "unsafe fetch destination", key: "remote.origin.fetch", value: "+refs/heads/*:refs/heads/*"},
		{name: "invalid boolean", key: "core.filemode", value: "unexpected"},
		{name: "partial clone filter", key: "remote.origin.partialclonefilter", value: "tree:0"},
		{name: "alternate branch remote", key: "branch.main.remote", value: "other"},
	} {
		t.Run(test.name, func(t *testing.T) {
			workspace, _ := testCheckout(t)

			combinedOutputOutput, combinedOutputErr := workspaceGitCommand(t.Context(), workspace, "config", test.key, test.value).CombinedOutput()
			if combinedOutputErr != nil {
				t.Fatalf("set unsafe fixture configuration: %v: %s", combinedOutputErr, combinedOutputOutput)
			}

			validateRepositoryErr := ValidateRepository(t.Context(), workspace, "example/project")
			if validateRepositoryErr == nil {
				t.Fatalf("ValidateRepository accepted %s=%q", test.key, test.value)
			}
		})
	}
}

func TestValidateRepositoryAcceptsBoundPartialClone(t *testing.T) {
	workspace, _ := testCheckout(t)
	for key, value := range map[string]string{
		"remote.origin.promisor":           "true",
		"remote.origin.partialclonefilter": "blob:none",
		"branch.main.remote":               "origin",
		"branch.main.merge":                "refs/heads/main",
	} {
		combinedOutputOutput, combinedOutputErr := workspaceGitCommand(t.Context(), workspace, "config", key, value).CombinedOutput()
		if combinedOutputErr != nil {
			t.Fatalf("set partial-clone fixture configuration: %v: %s", combinedOutputErr, combinedOutputOutput)
		}
	}

	validateRepositoryErr := ValidateRepository(t.Context(), workspace, "example/project")
	if validateRepositoryErr != nil {
		t.Fatalf("ValidateRepository rejected a bound partial clone: %v", validateRepositoryErr)
	}

	combinedOutputOutput2, combinedOutputErr2 := workspaceGitCommand(t.Context(), workspace, "config", "--add", "remote.origin.url", "https://github.com/example/project.git").CombinedOutput()
	if combinedOutputErr2 != nil {
		t.Fatalf("add duplicate origin configuration: %v: %s", combinedOutputErr2, combinedOutputOutput2)
	}

	validateRepositoryErr2 := ValidateRepository(t.Context(), workspace, "example/project")
	if validateRepositoryErr2 == nil {
		t.Fatal("ValidateRepository accepted ambiguous duplicate origin configuration")
	}
}

func TestRepositoryURL(t *testing.T) {
	tests := []struct {
		name, repository, wantURL string
		wantErr                   error
	}{
		{name: "empty", repository: "", wantErr: errInvalidRepository},
		{name: "parent owner", repository: "../project", wantErr: errInvalidRepository},
		{name: "parent project", repository: "example/..", wantErr: errInvalidRepository},
		{name: "dot project", repository: "example/.", wantErr: errInvalidRepository},
		{name: "extra component", repository: "example/project/extra", wantErr: errInvalidRepository},
		{name: "query", repository: "example/project?query", wantErr: errInvalidRepository},
		{name: "fragment", repository: "example/project#fragment", wantErr: errInvalidRepository},
		{name: "newline", repository: "example/project\n", wantErr: errInvalidRepository},
		{name: "external transport", repository: "ext::sh -c true", wantErr: errInvalidRepository},
		{name: "URL instead of identifier", repository: "https://github.com/example/project", wantErr: errInvalidRepository},
		{name: "dot github project", repository: "example/.github", wantURL: "https://github.com/example/.github.git"},
	}
	for _, test := range tests {
		t.Run(test.name, func(t *testing.T) {
			actual, err := RepositoryURL(test.repository)
			if !errors.Is(err, test.wantErr) {
				t.Fatalf("RepositoryURL(%q) error = %v, want %v", test.repository, err, test.wantErr)
			}

			if actual != test.wantURL {
				t.Errorf("RepositoryURL(%q) = %q, want %q", test.repository, actual, test.wantURL)
			}
		})
	}
}
