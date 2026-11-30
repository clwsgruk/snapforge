package validation

import (
	"context"
	"errors"
	"fmt"
	"os"
	"path/filepath"
	"time"
)

var errMissingSnapcraftRunner = errors.New("snapcraft validation worker is unavailable")

var errSnapcraftCleanupExit = errors.New("snapcraft cleanup exited unsuccessfully")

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
func (v SnapBuildValidator) Validate(ctx context.Context, input Input) (result Result, validationErr error) {
	result = Result{
		ValidatorID:              v.ID(),
		Status:                   "unavailable",
		Architecture:             input.Architecture,
		Commands:                 []CommandResult{},
		UnvalidatedArchitectures: []string{},
	}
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
	defer func() {
		// Cleanup needs its own deadline after a failed or cancelled build. The
		// validation queue remains occupied until this attempt has finished.
		cleanupContext, cancel := context.WithTimeout(context.WithoutCancel(ctx), 5*time.Minute)
		defer cancel()

		clean, cleanErr := runCommand(cleanupContext, v.Runner, "snapcraft clean --use-lxd", Command{
			Name: "snapcraft", Arguments: []string{"clean", "--use-lxd"},
			Directory: projectDirectory, LogPath: filepath.Join(input.OutputDir, "snapcraft-clean-final.log"),
		})

		result.Commands = append(result.Commands, clean)
		if cleanErr != nil || clean.ExitCode != 0 {
			// A failed cleanup is operational even when the build was rejected.
			// Keep the rejection for diagnostics without exposing it as the
			// returned error category used by remediation routing.
			validationDiagnostic := fmt.Sprint(validationErr)
			if cleanErr != nil {
				validationErr = fmt.Errorf("snapcraft cleanup: %w (validation error: %s)", cleanErr, validationDiagnostic)
			} else {
				validationErr = fmt.Errorf("%w: status %d (validation error: %s)", errSnapcraftCleanupExit, clean.ExitCode, validationDiagnostic)
			}
		}
	}()

	result, err = v.buildSnap(ctx, input, projectDirectory, projectSnapPath, result)
	if err != nil {
		return result, err
	}

	snapOutput := filepath.Join(input.OutputDir, "validation.snap")

	renameErr := os.Rename(projectSnapPath, snapOutput)
	if renameErr != nil {
		result.Status = "failed"

		return result, fmt.Errorf("move snap artifact into validation output: %w", renameErr)
	}

	result.SnapDigest, err = requireSnapDigest(snapOutput)
	if err != nil {
		return result, err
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
