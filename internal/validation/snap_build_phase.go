package validation

import (
	"context"
	"io"
	"os"
	"path/filepath"
	"strings"
)

// buildSnap retains ordered command evidence while recovering once from the
// specific LXD device conflict. Artifact transfer and cleanup stay in Validate.
func (v SnapBuildValidator) buildSnap(ctx context.Context, input Input, projectDirectory, projectSnapPath string, result Result) (Result, error) {
	buildLog := filepath.Join(input.OutputDir, "snapcraft-build.log")
	build, err := runCommand(ctx, v.Runner, "snapcraft pack --use-lxd", Command{
		Name:      "snapcraft",
		Arguments: []string{"pack", "--use-lxd", "--output", filepath.Base(projectSnapPath)},
		Directory: projectDirectory,
		LogPath:   buildLog,
	})
	result.Commands = append(result.Commands, build)

	if err != nil {
		return result, commandFailure("snap build", build.ExitCode, err)
	}

	if build.ExitCode == 0 {
		return result, nil
	}

	if !logContains(buildLog, "The device already exists") {
		result.Status = "failed"

		return result, commandFailure("snap build", build.ExitCode, err)
	}

	clean, err := runCommand(ctx, v.Runner, "snapcraft clean --use-lxd", Command{
		Name:      "snapcraft",
		Arguments: []string{"clean", "--use-lxd"},
		Directory: projectDirectory,
		LogPath:   filepath.Join(input.OutputDir, "snapcraft-clean.log"),
	})
	result.Commands = append(result.Commands, clean)

	if err != nil || clean.ExitCode != 0 {
		result.Status = "failed"

		return result, commandFailure("snapcraft LXD recovery", clean.ExitCode, err)
	}

	retry, err := runCommand(ctx, v.Runner, "snapcraft pack --use-lxd (retry)", Command{
		Name:      "snapcraft",
		Arguments: []string{"pack", "--use-lxd", "--output", filepath.Base(projectSnapPath)},
		Directory: projectDirectory,
		LogPath:   filepath.Join(input.OutputDir, "snapcraft-build-retry.log"),
	})
	result.Commands = append(result.Commands, retry)

	if err != nil || retry.ExitCode != 0 {
		result.Status = "failed"

		return result, commandFailure("snap build retry", retry.ExitCode, err)
	}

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
