package validation

import (
	"context"
	"os"
	"path/filepath"
	"testing"
	"time"
)

type fakeRunner struct{ calls int }

func (f *fakeRunner) Run(_ context.Context, _ string, _ []string, _ string, _ string) (int, time.Duration, error) {
	f.calls++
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
	if err := os.WriteFile(filepath.Join(output, "example.snap"), []byte("snap"), 0o640); err != nil {
		t.Fatalf("write snap fixture: %v", err)
	}
	result, err = (SnapBuildValidator{Runner: runner}).Validate(t.Context(), Input{
		ExecutionID: "validation-2", Repository: "snapcrafters/example", Workspace: workspace,
		BaseSHA: "abc", OutputDir: output, Architecture: "amd64",
	})
	if err != nil || result.Status != "passed" {
		t.Fatalf("Validate() = %#v, %v, want passed", result, err)
	}
}
