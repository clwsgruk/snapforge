package architecture_test

import (
	"path/filepath"
	"slices"
	"strings"
	"testing"
)

func TestCommandSourceLayout(t *testing.T) {
	t.Parallel()

	commands := filepath.Join(filepath.Dir(internalRoot(t)), "cmd")
	expected := map[string][]string{
		"snapforge": {
			"action.go", "classify.go", "dispatch.go", "help.go", "main.go", "recover.go",
			"repair.go", "scan.go", "serve_gateway.go", "state.go", "version.go",
		},
		"snapforge-dashboard": {"main.go"},
	}

	for directory, want := range expected {
		assertCommandFiles(t, filepath.Join(commands, directory), want)
	}
}

func assertCommandFiles(t *testing.T, directory string, want []string) {
	t.Helper()

	var names []string

	walkGoFiles(t, directory, func(_, relative string) {
		if !strings.HasSuffix(relative, "_test.go") {
			names = append(names, relative)
		}
	})

	if !slices.Equal(names, want) {
		t.Errorf("%s production files = %v, want %v", filepath.Base(directory), names, want)
	}
}
