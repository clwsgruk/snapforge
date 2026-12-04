package agent

import (
	"bytes"
	"context"
	"encoding/json"
	"errors"
	"fmt"
	"os"
	"os/exec"
	"path/filepath"
	"strings"
)

var errUnreadableProviderKey = errors.New("could not verify agent output against the private OpenRouter credential")

// ErrProviderOutputCredential indicates that an agent candidate included the job key.
var ErrProviderOutputCredential = errors.New("agent output contains the OpenRouter credential")

// checkProviderOutput keeps the job key out of publishable metadata, source,
// and native validation. Git searches binary files before the host encodes
// them into the candidate patch.
func checkProviderOutput(ctx context.Context, workspace string, input RunInput, result Result) error {
	path := input.Profile.credentialPath

	key, err := providerCredential(path)
	if err != nil {
		return err
	}

	data, err := json.Marshal(result)
	if err != nil {
		return fmt.Errorf("verify agent result: %w", err)
	}

	if bytes.Contains(data, key) || strings.Contains(result.Model, string(key)) {
		return ErrProviderOutputCredential
	}

	if input.Task.Purpose == Remediate {
		return checkWorkspaceForKey(ctx, workspace, path, key)
	}

	return nil
}

func providerCredential(path string) ([]byte, error) {
	if err := validateCredentialSource(path); err != nil {
		return nil, err
	}

	root, err := os.OpenRoot(filepath.Dir(path))
	if err != nil {
		return nil, errUnreadableProviderKey
	}

	defer func() { _ = root.Close() }()

	key, err := readRegular(root, filepath.Base(path), 4096)
	if err != nil || !providerKey.Match(key) {
		return nil, errUnreadableProviderKey
	}

	return key, nil
}

func checkWorkspaceForKey(ctx context.Context, workspace, keyPath string, key []byte) error {
	paths := workspaceGitCommand(ctx, workspace, "ls-files", "--cached", "--others", "--exclude-standard", "-z")

	files, err := paths.Output()
	if err != nil {
		return fmt.Errorf("check agent output paths: %w", err)
	}

	if bytes.Contains(files, key) {
		return ErrProviderOutputCredential
	}

	// Git grep skips symlinks. Candidate patches contain their target text.
	if err := checkSymlinkTargets(workspace, files, key); err != nil {
		return err
	}

	scan := workspaceGitCommand(ctx, workspace, "grep", "--untracked", "--text", "--quiet", "--fixed-strings", "-f", keyPath, "--")

	err = scan.Run()
	if err == nil {
		return ErrProviderOutputCredential
	}

	if exitErr, ok := errors.AsType[*exec.ExitError](err); !ok || exitErr.ExitCode() != 1 {
		return fmt.Errorf("check agent output files: %w", err)
	}

	return nil
}

func checkSymlinkTargets(workspace string, files, key []byte) error {
	root, err := os.OpenRoot(workspace)
	if err != nil {
		return err
	}
	defer func() { _ = root.Close() }() // A completed inspection determines the result.

	for path := range bytes.SplitSeq(bytes.TrimSuffix(files, []byte{0}), []byte{0}) {
		target, err := root.Readlink(filepath.FromSlash(string(path)))
		if err == nil && strings.Contains(target, string(key)) {
			return ErrProviderOutputCredential
		}
	}

	return nil
}
