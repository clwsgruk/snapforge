package architecture_test

import (
	"errors"
	"os/exec"
	"path/filepath"
	"strings"
	"testing"
)

const modulePath = "github.com/clwsgruk/snapforge"

// retiredRuntimeDependencies are external modules that must stay outside
// the Actions worker and dashboard.
var retiredRuntimeDependencies = []string{
	"github.com/dbos-inc",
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

func TestPackagesExcludeRetiredRuntime(t *testing.T) {
	t.Parallel()
	repository := filepath.Dir(internalRoot(t))

	for _, dependency := range packageDependencies(t, repository, "./cmd/...", "./internal/...") {
		if diagnostic := legacyDependencyDiagnostic(dependency); diagnostic != "" {
			t.Errorf("repository links %s: %s", dependency, diagnostic)
		}
	}
}

func TestWorkerDoesNotLinkDashboard(t *testing.T) {
	t.Parallel()
	repository := filepath.Dir(internalRoot(t))

	for _, dependency := range packageDependencies(t, repository, "./cmd/snapforge") {
		if dependency == modulePath+"/internal/dashboard" || strings.HasPrefix(dependency, modulePath+"/internal/dashboard/") {
			t.Errorf("worker links browser code through %s", dependency)
		}
	}
}

func legacyDependencyDiagnostic(dependency string) string {
	for _, retired := range retiredRuntimeDependencies {
		if dependency == retired || strings.HasPrefix(dependency, retired+"/") {
			return "retired runtime dependency"
		}
	}

	return ""
}

// packageDependencies lists the transitive dependencies of pattern and of its
// tests, including external _test packages. Test variants such as
// "p [p.test]" are reported by their import path.
func packageDependencies(t *testing.T, repository string, patterns ...string) []string {
	t.Helper()

	arguments := append([]string{"list", "-deps", "-test", "-f", "{{.ImportPath}}"}, patterns...)
	command := exec.CommandContext(t.Context(), "go", arguments...)
	command.Dir = repository

	output, err := command.Output()
	if err != nil {
		if exitErr, ok := errors.AsType[*exec.ExitError](err); ok {
			t.Fatalf("go list -deps %s: %v\n%s", patterns, err, exitErr.Stderr)
		}

		t.Fatalf("go list -deps %s: %v", patterns, err)
	}

	var dependencies []string

	for line := range strings.SplitSeq(strings.TrimSpace(string(output)), "\n") {
		path, _, _ := strings.Cut(line, " [")
		dependencies = append(dependencies, path)
	}

	return dependencies
}
