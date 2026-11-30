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
	Runner             CommandRunner
	RequireGuestSpread bool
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

	guestTests := ""
	if v.RequireGuestSpread {
		guestTests, err = prepareGuestSpread(ctx, projectDirectory, input.OutputDir)
		if err != nil {
			result.Diagnostic = err.Error()

			return result, err
		}

		if guestTests != "" {
			defer func() { _ = os.RemoveAll(guestTests) }() // The private test copy is disposable.

			if err := checkTools(ctx, v.Runner, "craft.spread"); err != nil {
				return result, err
			}
		}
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

	test, err := v.spreadCommand(projectDirectory, input.OutputDir, guestTests, snapOutput)
	if err != nil {
		result.Diagnostic = err.Error()

		return result, err
	}

	if test.Name != "" {
		name := "snapcraft test"
		if v.RequireGuestSpread {
			name = "Spread in isolated LXD guests"
		}

		evidence, runErr := runCommand(ctx, v.Runner, name, test)

		result.Commands = append(result.Commands, evidence)
		if runErr != nil || evidence.ExitCode != 0 {
			result.Status = "failed"

			return result, commandFailure("snap tests", evidence.ExitCode, runErr)
		}
	}

	result.Status = "passed"

	return result, nil
}

func (v SnapBuildValidator) spreadCommand(project, output, guestTests, snap string) (Command, error) {
	if v.RequireGuestSpread {
		if guestTests == "" {
			return Command{}, nil
		}

		if err := stageGuestSpreadArtifact(guestTests, snap); err != nil {
			return Command{}, err
		}

		return Command{
			Name: "craft.spread", Arguments: []string{"craft:"}, Directory: guestTests,
			LogPath: filepath.Join(output, "snapcraft-test.log"),
		}, nil
	}

	_, err := os.Stat(filepath.Join(project, "spread.yaml"))
	if errors.Is(err, os.ErrNotExist) {
		return Command{}, nil
	}

	if err != nil {
		return Command{}, fmt.Errorf("discover Spread configuration: %w", err)
	}

	return Command{
		Name: "snapcraft", Arguments: []string{"test"}, Directory: project,
		LogPath: filepath.Join(output, "snapcraft-test.log"),
	}, nil
}
