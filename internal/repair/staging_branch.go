package repair

import (
	"context"
	"fmt"
	"strings"
)

// existingStagingCommit only reuses a branch whose tree, base ancestry and full
// commit history match the validated checkout. A missing branch permits creation.
func (s GitHubStager) existingStagingCommit(ctx context.Context, workspace, baseSHA, branch, tree string) (string, bool, error) {
	remoteRef, err := s.run(ctx, workspace, "git", "ls-remote", "maintenance-fork", "refs/heads/"+branch)
	if err != nil {
		return "", false, fmt.Errorf("inspect staging branch: %w", err)
	}

	fields := strings.Fields(remoteRef)
	if len(fields) == 0 {
		return "", false, nil
	}

	if len(fields) != 2 || !repairRequestGitSHA.MatchString(fields[0]) || fields[1] != "refs/heads/"+branch {
		return "", false, errInvalidStagingRef
	}

	_, fetchErr := s.run(ctx, workspace, "git", "fetch", "maintenance-fork", fields[0])
	if fetchErr != nil {
		return "", false, fetchErr
	}

	bound, err := s.run(ctx, workspace, "git", "show", "-s", "--format=%T", fields[0])
	if err != nil {
		return "", false, err
	}

	if strings.TrimSpace(bound) != tree {
		return "", false, errStagingTreeMismatch
	}

	_, ancestryErr := s.run(ctx, workspace, "git", "merge-base", "--is-ancestor", baseSHA, fields[0])
	if ancestryErr != nil {
		return "", false, errStagingTreeMismatch
	}
	// Compare all parent trees and descriptions, so retries cannot reuse a
	// branch with a different commit split or messages.
	format := "--format=%T %s%n%b"

	local, err := s.run(ctx, workspace, "git", "log", "--reverse", format, baseSHA+"..HEAD")
	if err != nil {
		return "", false, err
	}

	remote, err := s.run(ctx, workspace, "git", "log", "--reverse", format, baseSHA+".."+fields[0])
	if err != nil {
		return "", false, err
	}

	if local != remote {
		return "", false, errStagingPlanMismatch
	}

	return fields[0], true, nil
}
