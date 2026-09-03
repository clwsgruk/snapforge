package validation

import (
	"context"
	"errors"
	"os"
	"path/filepath"
	"testing"
	"time"
)

type fakeRunner struct {
	calls       int
	produceSnap bool
}

func (f *fakeRunner) Run(_ context.Context, _ string, arguments []string, directory, _ string) (int, time.Duration, error) {
	f.calls++
	if f.produceSnap {
		if filepath.IsAbs(arguments[len(arguments)-1]) {
			return 1, time.Second, errors.New("snap output must be project-relative")
		}
		if err := os.WriteFile(filepath.Join(directory, arguments[len(arguments)-1]), []byte("snap"), 0o640); err != nil {
			return 1, time.Second, err
		}
	}
	return 0, time.Second, nil
}

func TestSnapBuildRequiresProducedSnap(t *testing.T) {
	t.Parallel()
	runner := &fakeRunner{}
	workspace, output := t.TempDir(), t.TempDir()
	result, err := (SnapBuildValidator{Runner: runner}).Validate(t.Context(), Input{
		ExecutionID: "validation-1", Repository: "snapcrafters/example", Workspace: workspace,
		BaseSHA: "abc", OutputDir: output, Architecture: "amd64",
	})
	if err == nil || result.Status != "failed" {
		t.Fatalf("Validate() = %#v, %v, want failed missing artifact", result, err)
	}
	runner.produceSnap = true
	result, err = (SnapBuildValidator{Runner: runner}).Validate(t.Context(), Input{
		ExecutionID: "validation-2", Repository: "snapcrafters/example", Workspace: workspace,
		BaseSHA: "abc", OutputDir: output, Architecture: "amd64",
	})
	if err != nil || result.Status != "passed" {
		t.Fatalf("Validate() = %#v, %v, want passed", result, err)
	}
	wantPath := filepath.Join(output, "validation.snap")
	if len(result.SnapPaths) != 1 || result.SnapPaths[0] != wantPath {
		t.Fatalf("SnapPaths = %q, want [%q]", result.SnapPaths, wantPath)
	}
}
