package validation

import (
	"context"
	"errors"
	"fmt"
	"io"
	"os"
	"path/filepath"
	"strings"
)

var errMissingSnapcraftRunner = errors.New("snapcraft validation worker is unavailable")

// SnapBuildValidator builds a native snap with Snapcraft's LXD provider and runs declared tests.
type SnapBuildValidator struct {
	Runner CommandRunner
}

// ID returns the stable validation profile identity.
func (SnapBuildValidator) ID() string { return "snapcraft-native-lxd" }

// Preflight verifies Snapcraft is installed on the dedicated runner before repair.
func (v SnapBuildValidator) Preflight(ctx context.Context) error {
	return checkTools(ctx, v.Runner, "snapcraft")
}

// Validate builds the snap and runs Snapcraft tests when the repository declares Spread configuration.
func (v SnapBuildValidator) Validate(ctx context.Context, input Input) (Result, error) {
	result := Result{ValidatorID: v.ID(), Status: "unavailable", Architecture: input.Architecture, Commands: []CommandResult{}, UnvalidatedArchitectures: []string{}}
	if v.Runner == nil {
		return result, errMissingSnapcraftRunner
	}

	mkdirAllErr := os.MkdirAll(input.OutputDir, 0o770)
	if mkdirAllErr != nil {
		return result, fmt.Errorf("create validation output: %w", mkdirAllErr)
	}

	chmodErr := os.Chmod(input.OutputDir, 0o770|os.ModeSetgid)
	if chmodErr != nil {
		return result, fmt.Errorf("set validation output permissions: %w", chmodErr)
	}

	projectDirectory, err := snapProjectDirectory(input)
	if err != nil {
		return result, fmt.Errorf("resolve workflow Snapcraft project: %w", err)
	}

	buildLog := filepath.Join(input.OutputDir, "snapcraft-build.log")

	projectSnap, err := os.CreateTemp(projectDirectory, ".snapforge-validation-*.snap")
	if err != nil {
		return result, fmt.Errorf("reserve project-local snap path: %w", err)
	}

	projectSnapPath := projectSnap.Name()

	joinErr := errors.Join(projectSnap.Close(), os.Remove(projectSnapPath))
	if joinErr != nil {
		return result, fmt.Errorf("prepare project-local snap path: %w", joinErr)
	}
	defer func() {
		// Successful output moves to validation.snap for subsequent validators.
		// Project-local cleanup is best-effort on failed builds; the registry
		// removes validation.snap after all dependent checks finish.
		_ = os.Remove(projectSnapPath)
	}()

	build, err := runCommand(ctx, v.Runner, "snapcraft pack --use-lxd", Command{
		Name:      "snapcraft",
		Arguments: []string{"pack", "--use-lxd", "--output", filepath.Base(projectSnapPath)},
		Directory: projectDirectory,
		LogPath:   buildLog,
	})
	result.Commands = append(result.Commands, build)

	if err != nil || build.ExitCode != 0 {
		if err != nil {
			return result, commandFailure("snap build", build.ExitCode, err)
		}

		if !logContains(buildLog, "The device already exists") {
			result.Status = "failed"

			return result, commandFailure("snap build", build.ExitCode, err)
		}

		cleanLog := filepath.Join(input.OutputDir, "snapcraft-clean.log")
		clean, cleanErr := runCommand(ctx, v.Runner, "snapcraft clean --use-lxd", Command{
			Name:      "snapcraft",
			Arguments: []string{"clean", "--use-lxd"},
			Directory: projectDirectory,
			LogPath:   cleanLog,
		})
		result.Commands = append(result.Commands, clean)

		if cleanErr != nil || clean.ExitCode != 0 {
			result.Status = "failed"

			return result, commandFailure("snapcraft LXD recovery", clean.ExitCode, cleanErr)
		}

		retryLog := filepath.Join(input.OutputDir, "snapcraft-build-retry.log")
		retry, retryErr := runCommand(ctx, v.Runner, "snapcraft pack --use-lxd (retry)", Command{
			Name:      "snapcraft",
			Arguments: []string{"pack", "--use-lxd", "--output", filepath.Base(projectSnapPath)},
			Directory: projectDirectory,
			LogPath:   retryLog,
		})
		result.Commands = append(result.Commands, retry)

		if retryErr != nil || retry.ExitCode != 0 {
			result.Status = "failed"

			return result, commandFailure("snap build retry", retry.ExitCode, retryErr)
		}
	}

	snapOutput := filepath.Join(input.OutputDir, "validation.snap")

	renameErr := os.Rename(projectSnapPath, snapOutput)
	if renameErr != nil {
		result.Status = "failed"

		return result, fmt.Errorf("move snap artifact into validation output: %w", renameErr)
	}

	_, statErr := os.Stat(filepath.Join(projectDirectory, "spread.yaml"))
	if statErr != nil && !errors.Is(statErr, os.ErrNotExist) {
		return result, fmt.Errorf("discover Spread configuration: %w", statErr)
	}

	if statErr == nil {
		testLog := filepath.Join(input.OutputDir, "snapcraft-test.log")
		test, runErr := runCommand(ctx, v.Runner, "snapcraft test", Command{
			Name:      "snapcraft",
			Arguments: []string{"test"},
			Directory: projectDirectory,
			LogPath:   testLog,
		})
		result.Commands = append(result.Commands, test)

		if runErr != nil || test.ExitCode != 0 {
			result.Status = "failed"

			return result, commandFailure("snap tests", test.ExitCode, runErr)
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
