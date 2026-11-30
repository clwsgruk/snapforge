package main

import (
	"context"
	"errors"
	"fmt"
	"os"
	"os/exec"
	"path/filepath"
	"strings"

	"github.com/clwsgruk/snapforge/internal/agent"
)

func resolveRepairBase(ctx context.Context, repository string) (string, error) {
	url, err := agent.RepositoryURL(repository)
	if err != nil {
		return "", err
	}

	output, err := runRepairGit(ctx, "", "ls-remote", url, "HEAD")
	if err != nil {
		return "", fmt.Errorf("resolve target default-branch base: %w", err)
	}

	fields := strings.Fields(output)
	if len(fields) < 2 || !repairRequestGitSHAForWorker(fields[0]) {
		return "", fmt.Errorf("%w: expected one commit ID", errRepairBaseResolution)
	}

	return fields[0], nil
}

func prepareRepairCheckout(ctx context.Context, repository, baseSHA, workspace string) error {
	url, err := agent.RepositoryURL(repository)
	if err != nil {
		return err
	}

	if _, err := os.Lstat(workspace); !errors.Is(err, os.ErrNotExist) {
		return errRepairWorkspaceExists
	}

	if err := os.MkdirAll(filepath.Dir(workspace), 0o750); err != nil {
		return err
	}

	if _, err := runRepairGit(ctx, "", "clone", "--filter=blob:none", "--no-checkout", "--", url, workspace); err != nil {
		return fmt.Errorf("clone repair target: %w", err)
	}

	if _, err := runRepairGit(ctx, workspace, "checkout", "--detach", baseSHA); err != nil {
		return fmt.Errorf("check out repair base: %w", err)
	}

	return agent.ValidateRepository(ctx, workspace, repository)
}

func runRepairGit(ctx context.Context, directory string, arguments ...string) (string, error) {
	command := exec.CommandContext(ctx, "git", arguments...)
	command.Dir = directory
	command.Env = agent.GitEnvironment()

	output, err := command.CombinedOutput()
	if err != nil {
		return "", fmt.Errorf("git %s: %w: %s", arguments[0], err, output)
	}

	return string(output), nil
}

func repairRequestGitSHAForWorker(value string) bool {
	if len(value) != 40 {
		return false
	}

	for _, character := range value {
		if character < '0' || character > '9' && (character < 'a' || character > 'f') {
			return false
		}
	}

	return true
}
