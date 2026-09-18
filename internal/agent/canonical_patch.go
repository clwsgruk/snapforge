package agent

import (
	"context"
	"errors"
	"fmt"
	"os"
	"path/filepath"
)

// canonicalPatch derives a host-owned patch from the verified checkout. An
// unchanged checkout has no patch; provider-nominated paths are never used.
func canonicalPatch(ctx context.Context, workspace, baseSHA, outputDirectory string) (string, error) {
	intent := workspaceGitCommand(ctx, workspace, "add", "--intent-to-add", "--all")

	output, err := intent.CombinedOutput()
	if err != nil {
		return "", fmt.Errorf("include new files in canonical patch: %w: %s", err, output)
	}

	patchPath := filepath.Join(outputDirectory, "change.patch")

	patch, err := createOutput(outputDirectory, "change.patch")
	if err != nil {
		return "", fmt.Errorf("create canonical agent patch: %w", err)
	}

	diff := workspaceGitCommand(ctx, workspace, "diff", "--no-ext-diff", "--no-textconv", "--binary", "--full-index", baseSHA, "--")
	diff.Stdout, diff.Stderr = patch, patch
	diffErr := diff.Run()

	closeErr := patch.Close()
	if diffErr != nil || closeErr != nil {
		if diffErr != nil {
			diffErr = fmt.Errorf("generate canonical agent patch: %w", diffErr)
		}

		return "", errors.Join(diffErr, closeErr)
	}

	info, err := os.Stat(patchPath)
	if err != nil {
		return "", fmt.Errorf("inspect canonical agent patch: %w", err)
	}

	if info.Size() == 0 {
		removeErr := os.Remove(patchPath)
		if removeErr != nil {
			return "", fmt.Errorf("remove empty canonical agent patch: %w", removeErr)
		}

		return "", nil
	}

	return patchPath, nil
}
