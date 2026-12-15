package agent

import (
	"context"
	"os"

	"github.com/clwsgruk/snapforge/internal/checkout"
)

// PrepareClassificationCheckout creates a minimal checkout at the reserved source commit.
func PrepareClassificationCheckout(ctx context.Context, repository, sha, dir string) error {
	url, err := RepositoryURL(repository)
	if err != nil {
		return err
	}

	if err := os.MkdirAll(dir, 0o700); err != nil {
		return err
	}

	if _, err := checkout.Run(ctx, dir, "init"); err != nil {
		return err
	}

	if _, err := checkout.Run(ctx, dir, "remote", "add", "origin", url); err != nil {
		return err
	}

	if _, err := checkout.Run(ctx, dir, "fetch", "--no-tags", "--depth=1", "origin", sha); err != nil {
		return err
	}

	if _, err := checkout.Run(ctx, dir, "checkout", "--detach", sha); err != nil {
		return err
	}

	return ValidateRepository(ctx, dir, repository)
}
