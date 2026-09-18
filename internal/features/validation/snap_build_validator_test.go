package validation

import (
	"context"
	"errors"
	"os"
	"path/filepath"
	"testing"
	"time"
)

var (
	errInvalidSnapOutput           = errors.New("snap output must be project-relative")
	errMissingInstanceCleanup      = errors.New("second command must clean the managed instance")
	errUnexpectedValidationCommand = errors.New("unexpected validation command")
)

type fakeRunner struct {
	calls       int
	produceSnap bool
	directory   string
}

func (f *fakeRunner) Run(_ context.Context, command Command) (int, time.Duration, error) {
	f.calls++

	f.directory = command.Directory
	if f.produceSnap {
		if filepath.IsAbs(command.Arguments[len(command.Arguments)-1]) {
			return 1, time.Second, errInvalidSnapOutput
		}

		writeFileErr := os.WriteFile(filepath.Join(command.Directory, command.Arguments[len(command.Arguments)-1]), []byte("snap"), 0o640)
		if writeFileErr != nil {
			return 1, time.Second, writeFileErr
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

	_, statErr := os.Stat(wantPath)
	if statErr != nil {
		t.Fatalf("temporary snap unavailable to subsequent validators: %v", statErr)
	}
}

type staleLXDRunner struct {
	calls int
}

func (r *staleLXDRunner) Run(_ context.Context, command Command) (int, time.Duration, error) {
	r.calls++
	switch r.calls {
	case 1:
		writeFileErr := os.WriteFile(command.LogPath, []byte("Error: The device already exists\n"), 0o640)
		if writeFileErr != nil {
			return 1, time.Second, writeFileErr
		}

		return 1, time.Second, nil
	case 2:
		if command.Arguments[0] != "clean" {
			return 1, time.Second, errMissingInstanceCleanup
		}

		return 0, time.Second, nil
	case 3:
		return 0, time.Second, os.WriteFile(filepath.Join(command.Directory, command.Arguments[len(command.Arguments)-1]), []byte("snap"), 0o640)
	default:
		return 1, time.Second, errUnexpectedValidationCommand
	}
}

func TestSnapBuildRecoversStaleLXDDevice(t *testing.T) {
	t.Parallel()

	runner := &staleLXDRunner{}

	result, err := (SnapBuildValidator{Runner: runner}).Validate(t.Context(), Input{
		ExecutionID: "validation-1", Repository: "snapcrafters/example", Workspace: t.TempDir(),
		BaseSHA: "abc", OutputDir: t.TempDir(), Architecture: "amd64",
	})
	if err != nil || result.Status != "passed" {
		t.Fatalf("Validate() = %#v, %v, want recovered build", result, err)
	}

	if runner.calls != 3 || len(result.Commands) != 3 {
		t.Fatalf("validation commands = %d runner calls and %#v, want build, clean, build", runner.calls, result.Commands)
	}
}
