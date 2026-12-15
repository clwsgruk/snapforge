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
	errUnexpectedValidationCommand = errors.New("unexpected validation command")
)

func TestSnapBuildRequiresProducedSnap(t *testing.T) {
	runner := &buildScriptRunner{steps: []buildCommandStep{{operation: "pack"}}}

	result, err := (SnapBuildValidator{Runner: runner}).Validate(t.Context(), Input{Workspace: t.TempDir(), OutputDir: t.TempDir()})
	if !errors.Is(err, os.ErrNotExist) || IsRejected(err) || result.Status != "failed" {
		t.Fatalf("missing snap: %+v, %v", result, err)
	}
}

func successfulPack() *buildScriptRunner {
	return &buildScriptRunner{steps: []buildCommandStep{{operation: "pack", produceSnap: true}}}
}

type buildScriptRunner struct {
	steps    []buildCommandStep
	commands []Command
}

type buildCommandStep struct {
	operation   string
	exit        int
	err         error
	log         string
	produceSnap bool
}

func (r *buildScriptRunner) Run(_ context.Context, command Command) (int, time.Duration, error) {
	index := len(r.commands)

	r.commands = append(r.commands, command)
	if index >= len(r.steps) {
		if command.Name == "snapcraft" && len(command.Arguments) == 2 && command.Arguments[0] == "clean" && command.Arguments[1] == "--use-lxd" {
			return 0, time.Second, nil
		}

		return 1, time.Second, errUnexpectedValidationCommand
	}

	step := r.steps[index]
	if command.Name != "snapcraft" || len(command.Arguments) == 0 || command.Arguments[0] != step.operation {
		return 1, time.Second, errUnexpectedValidationCommand
	}

	if step.log != "" {
		if err := os.WriteFile(command.LogPath, []byte(step.log), 0o640); err != nil {
			return 1, time.Second, err
		}
	}

	if step.produceSnap {
		if len(command.Arguments) != 4 || command.Arguments[1] != "--use-lxd" || command.Arguments[2] != "--output" || filepath.IsAbs(command.Arguments[3]) {
			return 1, time.Second, errInvalidSnapOutput
		}

		if err := os.WriteFile(filepath.Join(command.Directory, command.Arguments[3]), []byte("snap"), 0o640); err != nil {
			return 1, time.Second, err
		}
	}

	return step.exit, time.Second, step.err
}

func TestSnapBuildRecoversStaleLXDDevice(t *testing.T) {
	t.Parallel()

	runner := &buildScriptRunner{steps: []buildCommandStep{
		{operation: "pack", exit: 1, log: "Error: The device already exists\n"},
		{operation: "clean"},
		{operation: "pack", produceSnap: true},
	}}

	result, err := (SnapBuildValidator{Runner: runner}).Validate(t.Context(), Input{
		ExecutionID: "validation-1", Repository: "snapcrafters/example", Workspace: t.TempDir(),
		BaseSHA: "abc", OutputDir: t.TempDir(), Architecture: "amd64",
	})
	if err != nil || result.Status != "passed" {
		t.Fatalf("Validate() = %#v, %v, want recovered build", result, err)
	}

	if len(runner.commands) != 4 || len(result.Commands) != 4 {
		t.Fatalf("validation commands = %d runner calls and %#v, want build, clean, build, clean", len(runner.commands), result.Commands)
	}

	for i, want := range []string{"snapcraft pack --use-lxd", "snapcraft clean --use-lxd", "snapcraft pack --use-lxd (retry)"} {
		if result.Commands[i].Name != want {
			t.Errorf("result command[%d] = %q, want %q", i, result.Commands[i].Name, want)
		}
	}
}

func TestSnapBuildCommandFailures(t *testing.T) {
	stale := buildCommandStep{operation: "pack", exit: 1, log: "The device already exists\n"}
	for _, test := range []struct {
		name        string
		steps       []buildCommandStep
		wantStatus  string
		wantCause   error
		wantFailure string
	}{
		{name: "ordinary build rejection does not recover", steps: []buildCommandStep{{operation: "pack", exit: 2, log: "compiler failed"}}, wantStatus: "failed", wantFailure: "snap build exited with status 2"},
		{name: "worker error does not recover", steps: []buildCommandStep{{operation: "pack", err: errWorkerUnavailable, log: "The device already exists"}}, wantStatus: "unavailable", wantCause: errWorkerUnavailable},
		{name: "LXD recovery failed", steps: []buildCommandStep{stale, {operation: "clean", exit: 3}}, wantStatus: "failed", wantCause: errSnapcraftCleanupExit},
		{name: "clean worker error", steps: []buildCommandStep{stale, {operation: "clean", err: errWorkerUnavailable}}, wantStatus: "failed", wantCause: errWorkerUnavailable},
		{name: "retry rejection", steps: []buildCommandStep{stale, {operation: "clean"}, {operation: "pack", exit: 4}}, wantStatus: "failed", wantFailure: "snap build retry exited with status 4"},
		{name: "retry worker error", steps: []buildCommandStep{stale, {operation: "clean"}, {operation: "pack", err: errWorkerUnavailable}}, wantStatus: "failed", wantCause: errWorkerUnavailable},
	} {
		t.Run(test.name, func(t *testing.T) {
			runner := &buildScriptRunner{steps: test.steps}

			result, err := (SnapBuildValidator{Runner: runner}).Validate(t.Context(), Input{Workspace: t.TempDir(), OutputDir: t.TempDir()})
			if result.Status != test.wantStatus {
				t.Errorf("status = %q, want %q", result.Status, test.wantStatus)
			}

			failure, isFailure := errors.AsType[*Failure](err)
			if isFailure != (test.wantFailure != "") {
				t.Fatalf("error = %v, want Failure reason %q", err, test.wantFailure)
			}

			if isFailure && failure.Reason != test.wantFailure {
				t.Errorf("Failure reason = %q, want %q", failure.Reason, test.wantFailure)
			}

			if test.wantCause != nil && !errors.Is(err, test.wantCause) {
				t.Errorf("error = %v, want cause %v", err, test.wantCause)
			}

			if len(runner.commands) != len(test.steps)+1 || len(result.Commands) != len(test.steps)+1 {
				t.Fatalf("command counts = %d/%d, want %d", len(runner.commands), len(result.Commands), len(test.steps)+1)
			}

			for i, step := range test.steps {
				if runner.commands[i].Name != "snapcraft" || runner.commands[i].Arguments[0] != step.operation {
					t.Errorf("command[%d] = %+v, want snapcraft %s", i, runner.commands[i], step.operation)
				}

				if result.Commands[i].ExitCode != step.exit {
					t.Errorf("command[%d] exit = %d, want %d", i, result.Commands[i].ExitCode, step.exit)
				}
			}
		})
	}
}

func TestSnapBuildCleanupFailureIsOperational(t *testing.T) {
	for _, cause := range []error{nil, context.Canceled} {
		runner := &buildScriptRunner{steps: []buildCommandStep{
			{operation: "pack", exit: 2, err: cause},
			{operation: "clean", exit: 3},
		}}

		result, err := (SnapBuildValidator{Runner: runner}).Validate(t.Context(), Input{Workspace: t.TempDir(), OutputDir: t.TempDir()})
		if len(result.Commands) != 2 || !errors.Is(err, errSnapcraftCleanupExit) || IsRejected(err) || cause != nil && !errors.Is(err, cause) {
			t.Fatalf("cleanup after pack error %v: result=%+v err=%v", cause, result, err)
		}
	}
}
