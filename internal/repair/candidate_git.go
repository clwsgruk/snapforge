package repair

import (
	"context"
	"errors"
	"fmt"
	"os"
	"path/filepath"
	"strings"

	"github.com/clwsgruk/snapforge/internal/checkout"
	"github.com/clwsgruk/snapforge/internal/operation"
)

var (
	errInvalidCandidateTree = errors.New("invalid candidate tree ID")
	errPrivateRepairPatch   = errors.New("candidate patch cannot be published safely")
)

func prepareCandidateTree(ctx context.Context, request LoopRequest, iteration int, result Result) (candidateInput, string, error) {
	patch, err := readCandidatePatch(result.PatchPath)
	if errors.Is(err, errInvalidCandidatePatch) || err == nil && !operation.PublicPatchSafe(patch) {
		return candidateInput{}, "", errPrivateRepairPatch
	}

	if err != nil {
		return candidateInput{}, "", err
	}

	root, err := os.MkdirTemp(request.OutputRoot, ".validation-tree-")
	if err != nil {
		return candidateInput{}, "", err
	}

	patchPath, workspace := filepath.Join(root, "candidate.patch"), filepath.Join(root, "workspace")
	if err := os.WriteFile(patchPath, patch, 0o600); err != nil {
		removeCandidateWorktree(workspace)

		return candidateInput{}, "", err
	}

	tree, changed, err := candidateTreeAndPaths(ctx, result.Workspace, request.BaseSHA, patchPath, workspace)
	if err != nil {
		removeCandidateWorktree(workspace)

		return candidateInput{}, "", err
	}

	return candidateInput{
		Request: request, Iteration: iteration, Agent: result, TreeSHA: tree, Changed: changed,
		Patch: patch, PatchDigest: operation.PayloadDigest(patch),
	}, workspace, nil
}

func removeCandidateWorktree(workspace string) {
	_ = os.RemoveAll(filepath.Dir(workspace)) // Disposable private directory, with no external consumers.
}

// candidateTreeAndPaths applies the host-derived patch at the recorded base.
// The fresh checkout has clean configuration, pinned ancestry and no remote.
func candidateTreeAndPaths(ctx context.Context, source, baseSHA, patchPath, workspace string) (string, []string, error) {
	if err := cloneCandidateHistory(ctx, source, workspace, baseSHA); err != nil {
		return "", nil, err
	}

	run := func(command string, args ...string) (string, error) {
		return checkout.Run(ctx, workspace, command, args...)
	}

	if _, err := run("read-tree", baseSHA); err != nil {
		return "", nil, fmt.Errorf("read candidate base: %w", err)
	}

	if _, err := run("apply", "--cached", "--binary", "--whitespace=nowarn", patchPath); err != nil {
		return "", nil, fmt.Errorf("apply candidate to temporary index: %w", err)
	}

	tree, err := run("write-tree")
	if err != nil {
		return "", nil, fmt.Errorf("write candidate tree: %w", err)
	}

	tree = strings.TrimSpace(tree)
	if !repairRequestGitSHA.MatchString(tree) {
		return "", nil, errInvalidCandidateTree
	}

	names, err := run("diff", "--cached", "--name-only", "--no-renames", "-z", baseSHA)
	if err != nil {
		return "", nil, fmt.Errorf("list candidate paths: %w", err)
	}

	changed := []string{}

	for name := range strings.SplitSeq(strings.TrimSuffix(names, "\x00"), "\x00") {
		if name == "" {
			continue
		}

		changed = append(changed, name)
	}

	if len(changed) == 0 {
		return "", nil, errNoRepositoryChanges
	}

	if _, err := run("checkout-index", "--all"); err != nil {
		return "", nil, fmt.Errorf("materialize candidate for validation: %w", err)
	}

	return tree, changed, nil
}

func cloneCandidateHistory(ctx context.Context, source, destination, baseSHA string) error {
	clone := checkout.Command(ctx, "", "clone", "--local", "--no-hardlinks", "--no-checkout",
		"--config", "core.hooksPath=/dev/null", "--config", "core.fsmonitor=false", "--", source, destination)

	clone.Env = append(clone.Env, "GIT_ALLOW_PROTOCOL=file")
	if output, err := clone.CombinedOutput(); err != nil {
		return fmt.Errorf("copy pinned Git ancestry: %w: %s", err, output)
	}

	for _, args := range [][]string{{"remote", "remove", "origin"}, {"update-ref", "--no-deref", "HEAD", baseSHA}} {
		command := checkout.Command(ctx, destination, args...)
		if output, err := command.CombinedOutput(); err != nil {
			return fmt.Errorf("seal candidate Git configuration: %w: %s", err, output)
		}
	}

	return nil
}
