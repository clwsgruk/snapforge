package remediation

import (
	"context"
	"fmt"
)

// prepareStagingCheckout applies the validated patch to a fresh checkout pinned
// to the approved base. The caller owns the temporary checkout's lifetime.
func (s GitHubStager) prepareStagingCheckout(ctx context.Context, workspace string, input StageInput) error {
	_, cloneErr := s.run(ctx, "", "git", "clone", "--filter=blob:none", "https://github.com/"+input.Repository+".git", workspace)
	if cloneErr != nil {
		return cloneErr
	}

	_, fetchErr := s.run(ctx, workspace, "git", "fetch", "origin", input.BaseSHA)
	if fetchErr != nil {
		return fetchErr
	}

	_, checkoutErr := s.run(ctx, workspace, "git", "checkout", "--detach", input.BaseSHA)
	if checkoutErr != nil {
		return checkoutErr
	}

	_, applyErr := s.run(ctx, workspace, "git", "apply", "--index", input.PatchPath)
	if applyErr != nil {
		return fmt.Errorf("apply validated patch in fresh staging checkout: %w", applyErr)
	}

	return nil
}

// ensureStagingFork verifies the expected owner repository exists after any fork
// creation. The authenticated GitHub actor must create the expected fork.
func (s GitHubStager) ensureStagingFork(ctx context.Context, repository, fork string, beforeWrite func(context.Context) error) error {
	_, viewErr := s.run(ctx, "", "gh", "repo", "view", fork, "--json", "name")
	if viewErr != nil {
		if beforeWrite != nil {
			if err := beforeWrite(ctx); err != nil {
				return err
			}
		}

		_, forkErr := s.run(ctx, "", "gh", "repo", "fork", repository, "--clone=false")
		if forkErr != nil {
			return fmt.Errorf("create staging fork: %w", forkErr)
		}

		_, verifyErr := s.run(ctx, "", "gh", "repo", "view", fork, "--json", "name")
		if verifyErr != nil {
			return fmt.Errorf("authenticated GitHub actor did not create expected fork %s: %w", fork, verifyErr)
		}
	}

	return nil
}
