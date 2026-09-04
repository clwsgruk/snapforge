package validation

import (
	"context"
	"errors"
	"fmt"
	"io"
	"os"
	"os/exec"
	"path/filepath"
	"strings"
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
	projectSnap, err := os.CreateTemp(input.Workspace, ".snapcrafters-monitor-validation-*.snap")
	if err != nil {
		return result, fmt.Errorf("reserve project-local snap path: %w", err)
	}
	projectSnapPath := projectSnap.Name()
	if err := errors.Join(projectSnap.Close(), os.Remove(projectSnapPath)); err != nil {
		return result, fmt.Errorf("prepare project-local snap path: %w", err)
	}
	defer func() {
		// The artifact is normally moved below; cleanup is best-effort on failed builds.
		_ = os.Remove(projectSnapPath)
	}()
	exitCode, duration, err := v.Runner.Run(ctx, "snapcraft", []string{"pack", "--use-lxd", "--output", filepath.Base(projectSnapPath)}, input.Workspace, buildLog)
	result.Commands = append(result.Commands, CommandResult{Name: "snapcraft pack --use-lxd", ExitCode: exitCode, DurationMS: duration.Milliseconds(), LogPath: buildLog})
	if err != nil || exitCode != 0 {
		if !logContains(buildLog, "The device already exists") {
			result.Status = "failed"
			return result, errors.Join(err, fmt.Errorf("snap build exited with status %d", exitCode))
		}
		cleanLog := filepath.Join(input.OutputDir, "snapcraft-clean.log")
		cleanExitCode, cleanDuration, cleanErr := v.Runner.Run(ctx, "snapcraft", []string{"clean", "--use-lxd"}, input.Workspace, cleanLog)
		result.Commands = append(result.Commands, CommandResult{
			Name: "snapcraft clean --use-lxd", ExitCode: cleanExitCode,
			DurationMS: cleanDuration.Milliseconds(), LogPath: cleanLog,
		})
		if cleanErr != nil || cleanExitCode != 0 {
			result.Status = "failed"
			return result, errors.Join(cleanErr, fmt.Errorf("snapcraft LXD recovery exited with status %d", cleanExitCode))
		}
		retryLog := filepath.Join(input.OutputDir, "snapcraft-build-retry.log")
		exitCode, duration, err = v.Runner.Run(ctx, "snapcraft", []string{"pack", "--use-lxd", "--output", filepath.Base(projectSnapPath)}, input.Workspace, retryLog)
		result.Commands = append(result.Commands, CommandResult{
			Name: "snapcraft pack --use-lxd (retry)", ExitCode: exitCode,
			DurationMS: duration.Milliseconds(), LogPath: retryLog,
		})
		if err != nil || exitCode != 0 {
			result.Status = "failed"
			return result, errors.Join(err, fmt.Errorf("snap build retry exited with status %d", exitCode))
		}
	}
	snapOutput := filepath.Join(input.OutputDir, "validation.snap")
	if err := os.Rename(projectSnapPath, snapOutput); err != nil {
		result.Status = "failed"
		return result, fmt.Errorf("move snap artifact into validation output: %w", err)
	}
	result.SnapPaths = []string{snapOutput}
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

func logContains(path, text string) bool {
	file, err := os.Open(path)
	if err != nil {
		return false
	}
	defer func() { _ = file.Close() }() // A failed close cannot affect a read-only diagnostic.
	contents, err := io.ReadAll(io.LimitReader(file, 1<<20))
	return err == nil && strings.Contains(string(contents), text)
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
