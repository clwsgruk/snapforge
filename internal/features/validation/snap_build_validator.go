package validation

import (
	"context"
	"errors"
	"fmt"
	"os"
	"os/exec"
	"path/filepath"
	"sort"
	"time"
)

// CommandRunner executes validation commands on the dedicated worker.
type CommandRunner interface {
	Run(context.Context, string, []string, string, string) (int, time.Duration, error)
}

// SnapBuildValidator builds a native snap with Snapcraft's LXD provider and runs declared tests.
type SnapBuildValidator struct {
	Runner CommandRunner
}

// ID returns the stable validation profile identity.
func (SnapBuildValidator) ID() string { return "snapcraft-native-lxd" }

// Validate builds the snap and runs Snapcraft tests when the repository declares Spread configuration.
func (v SnapBuildValidator) Validate(ctx context.Context, input Input) (Result, error) {
	result := Result{ValidatorID: v.ID(), Status: "unavailable", Architecture: input.Architecture, Commands: []CommandResult{}, SnapPaths: []string{}, UnvalidatedArchitectures: []string{}}
	if v.Runner == nil {
		return result, errors.New("snapcraft validation worker is unavailable")
	}
	if err := os.MkdirAll(input.OutputDir, 0o770); err != nil {
		return result, fmt.Errorf("create validation output: %w", err)
	}
	if err := os.Chmod(input.OutputDir, 0o770); err != nil {
		return result, fmt.Errorf("set validation output permissions: %w", err)
	}
	buildLog := filepath.Join(input.OutputDir, "snapcraft-build.log")
	snapOutput := filepath.Join(input.OutputDir, "validation.snap")
	exitCode, duration, err := v.Runner.Run(ctx, "snapcraft", []string{"pack", "--use-lxd", "--output", snapOutput}, input.Workspace, buildLog)
	result.Commands = append(result.Commands, CommandResult{Name: "snapcraft pack --use-lxd", ExitCode: exitCode, DurationMS: duration.Milliseconds(), LogPath: buildLog})
	if err != nil || exitCode != 0 {
		result.Status = "failed"
		return result, errors.Join(err, fmt.Errorf("snap build exited with status %d", exitCode))
	}
	paths, err := filepath.Glob(filepath.Join(input.OutputDir, "*.snap"))
	if err != nil || len(paths) == 0 {
		result.Status = "failed"
		return result, errors.Join(err, errors.New("snap build produced no .snap artifact"))
	}
	sort.Strings(paths)
	result.SnapPaths = paths
	if _, err := os.Stat(filepath.Join(input.Workspace, "spread.yaml")); err == nil {
		testLog := filepath.Join(input.OutputDir, "snapcraft-test.log")
		exitCode, duration, runErr := v.Runner.Run(ctx, "snapcraft", []string{"test"}, input.Workspace, testLog)
		result.Commands = append(result.Commands, CommandResult{Name: "snapcraft test", ExitCode: exitCode, DurationMS: duration.Milliseconds(), LogPath: testLog})
		if runErr != nil || exitCode != 0 {
			result.Status = "failed"
			return result, errors.Join(runErr, fmt.Errorf("snap tests exited with status %d", exitCode))
		}
	}
	result.Status = "passed"
	return result, nil
}

// LocalCommandRunner executes commands for a dedicated, credential-free validation worker.
type LocalCommandRunner struct{}

// Run captures command output in a bounded external artifact file.
func (LocalCommandRunner) Run(ctx context.Context, name string, arguments []string, directory, logPath string) (int, time.Duration, error) {
	started := time.Now()
	log, err := os.OpenFile(logPath, os.O_CREATE|os.O_WRONLY|os.O_TRUNC, 0o640)
	if err != nil {
		return 1, 0, err
	}
	command := exec.CommandContext(ctx, name, arguments...)
	command.Dir, command.Stdout, command.Stderr = directory, log, log
	runErr := command.Run()
	closeErr := log.Close()
	exitCode := 0
	var exitError *exec.ExitError
	if errors.As(runErr, &exitError) {
		exitCode, runErr = exitError.ExitCode(), nil
	} else if runErr != nil {
		exitCode = 1
	}
	return exitCode, time.Since(started), errors.Join(runErr, closeErr)
}
