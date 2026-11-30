package architecture_test

import (
	"errors"
	"os/exec"
	"path/filepath"
	"strings"
	"testing"
)

const modulePath = "github.com/clwsgruk/snapforge"

// isolatedPackages cover the release binaries and Actions pipeline packages.
var isolatedPackages = []string{
	"cmd/snapforge",
	"cmd/snapforge-dashboard",
	"internal/agent",
	"internal/features/dashboard/branch",
	"internal/features/remediation",
	"internal/features/validation",
	"internal/github",
	"internal/httpserver",
	"internal/ledger",
	"internal/observation",
	"internal/operation",
	"internal/snapshot",
}

// legacyDependencies are package paths, or path prefixes ending in "/", that
// isolated packages must not link.
var legacyDependencies = []string{
	modulePath + "/internal/execution",
	modulePath + "/internal/state",
	modulePath + "/internal/runner",
	modulePath + "/internal/features/maintenance",
	modulePath + "/internal/httpserver/legacy",
	modulePath + "/cmd/snapforge-legacy",
	"github.com/dbos-inc/",
	"github.com/mattn/go-sqlite3",
	"modernc.org/sqlite",
}

func TestModuleGraphExcludesLegacyRuntime(t *testing.T) {
	t.Parallel()

	command := exec.CommandContext(t.Context(), "go", "list", "-m", "-f", "{{.Path}}", "all")
	command.Dir = filepath.Dir(internalRoot(t))

	output, err := command.CombinedOutput()
	if err != nil {
		t.Fatalf("list module graph: %v\n%s", err, output)
	}

	for module := range strings.FieldsSeq(string(output)) {
		if diagnostic := legacyDependencyDiagnostic(module); diagnostic != "" {
			t.Errorf("module graph includes %s: %s", module, diagnostic)
		}
	}
}

func TestIsolatedPackagesDoNotLinkTheLegacyRuntime(t *testing.T) {
	t.Parallel()

	repository := filepath.Dir(internalRoot(t))

	for _, pkg := range isolatedPackages {
		t.Run(pkg, func(t *testing.T) {
			t.Parallel()

			for _, dependency := range packageDependencies(t, repository, "./"+pkg) {
				if diagnostic := legacyDependencyDiagnostic(dependency); diagnostic != "" {
					t.Errorf("%s links %s: %s", pkg, dependency, diagnostic)
				}
			}
		})
	}
}

func TestLegacyDependencyDiagnostic(t *testing.T) {
	t.Parallel()

	for _, tc := range []struct {
		dependency string
		forbidden  bool
	}{
		{dependency: modulePath + "/internal/execution", forbidden: true},
		{dependency: modulePath + "/internal/state", forbidden: true},
		{dependency: modulePath + "/internal/runner", forbidden: true},
		{dependency: modulePath + "/internal/features/maintenance", forbidden: true},
		{dependency: modulePath + "/internal/httpserver/legacy", forbidden: true},
		{dependency: modulePath + "/cmd/snapforge-legacy", forbidden: true},
		{dependency: "github.com/dbos-inc/dbos-transact-golang/dbos", forbidden: true},
		{dependency: "github.com/mattn/go-sqlite3", forbidden: true},
		{dependency: "modernc.org/sqlite/lib", forbidden: true},
		{dependency: modulePath + "/internal/statefile"},
		{dependency: modulePath + "/internal/features/collection"},
		{dependency: modulePath + "/internal/snapshot"},
		{dependency: "modernc.org/sqlitex"},
	} {
		if got := legacyDependencyDiagnostic(tc.dependency) != ""; got != tc.forbidden {
			t.Errorf("legacyDependencyDiagnostic(%q) forbidden = %t, want %t", tc.dependency, got, tc.forbidden)
		}
	}
}

func legacyDependencyDiagnostic(dependency string) string {
	for _, legacy := range legacyDependencies {
		if dependency == legacy || strings.HasPrefix(dependency, strings.TrimSuffix(legacy, "/")+"/") {
			return "isolated packages must not depend on DBOS, SQLite or the host runner"
		}
	}

	return ""
}

// packageDependencies lists the transitive dependencies of pattern and of its
// tests, including external _test packages. Test variants such as
// "p [p.test]" are reported by their import path.
func packageDependencies(t *testing.T, repository, pattern string) []string {
	t.Helper()

	command := exec.CommandContext(t.Context(), "go", "list", "-deps", "-test", "-f", "{{.ImportPath}}", pattern)
	command.Dir = repository

	output, err := command.Output()
	if err != nil {
		if exitErr, ok := errors.AsType[*exec.ExitError](err); ok {
			t.Fatalf("go list -deps %s: %v\n%s", pattern, err, exitErr.Stderr)
		}

		t.Fatalf("go list -deps %s: %v", pattern, err)
	}

	var dependencies []string

	for line := range strings.SplitSeq(strings.TrimSpace(string(output)), "\n") {
		path, _, _ := strings.Cut(line, " [")
		dependencies = append(dependencies, path)
	}

	return dependencies
}
