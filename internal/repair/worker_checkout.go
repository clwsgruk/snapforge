package repair

import (
	"context"
	"errors"
	"fmt"
	"os"
	"path/filepath"
	"strings"

	"github.com/clwsgruk/snapforge/internal/agent"
	"github.com/clwsgruk/snapforge/internal/checkout"
)

var (
	errRepairBaseResolution  = errors.New("target default-branch HEAD is invalid")
	errRepairWorkspaceExists = errors.New("repair workspace must not already exist")
)

func resolveRepairBase(ctx context.Context, repository string) (string, error) {
	url, err := agent.RepositoryURL(repository)
	if err != nil {
		return "", err
	}

	output, err := checkout.Run(ctx, "", "ls-remote", url, "HEAD")
	if err != nil {
		return "", fmt.Errorf("resolve target default-branch base: %w", err)
	}

	fields := strings.Fields(output)
	if len(fields) < 2 || !repairRequestGitSHA.MatchString(fields[0]) {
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

	if _, err := checkout.Run(ctx, "", "clone", "--filter=blob:none", "--no-checkout", "--", url, workspace); err != nil {
		return fmt.Errorf("clone repair target: %w", err)
	}

	if _, err := checkout.Run(ctx, workspace, "checkout", "--detach", baseSHA); err != nil {
		return fmt.Errorf("check out repair base: %w", err)
	}

	return agent.ValidateRepository(ctx, workspace, repository)
}
