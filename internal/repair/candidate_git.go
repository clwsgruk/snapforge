package repair

import (
	"context"
	"errors"
	"fmt"
	"os"
	"os/exec"
	"path/filepath"
	"strings"

	"github.com/clwsgruk/snapforge/internal/agent"
	"github.com/clwsgruk/snapforge/internal/operation"
)

var (
	errInvalidCandidateTree = errors.New("invalid candidate tree ID")
	errPrivateRepairPatch   = errors.New("candidate patch cannot be published safely")
)

func prepareCandidateTree(ctx context.Context, request LoopRequest, iteration int, result Result) (candidateInput, string, error) {
	patch, err := readCandidatePatch(result.PatchPath)
	if isInlineRepair(request.Run.Workflow) && (errors.Is(err, errInvalidCandidatePatch) || err == nil && !operation.PublicPatchSafe(patch)) {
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
// A nonempty destination receives the complete candidate in a fresh Git
// checkout with clean configuration, pinned ancestry and no remote.
func candidateTreeAndPaths(ctx context.Context, workspace, baseSHA, patchPath, destination string) (string, []string, error) {
	temporary, err := os.MkdirTemp(filepath.Dir(patchPath), ".candidate-index-")
	if err != nil {
		return "", nil, err
	}
	defer func() { _ = os.RemoveAll(temporary) }() // The verified tree is already stored in Git objects.

	if destination != "" {
		if err := cloneCandidateHistory(ctx, workspace, destination, baseSHA); err != nil {
			return "", nil, err
		}

		workspace = destination
	}

	environment := agent.GitEnvironment()
	if destination == "" {
		environment = append(environment, "GIT_INDEX_FILE="+filepath.Join(temporary, "index"))
	}

	run := func(arguments ...string) (string, error) {
		arguments = append([]string{
			"-c", "safe.directory=" + workspace,
			"-c", "core.hooksPath=/dev/null",
			"-c", "core.fsmonitor=false",
			"-c", "core.attributesFile=/dev/null",
		}, arguments...)
		command := exec.CommandContext(ctx, "git", arguments...)
		command.Dir = workspace
		command.Env = environment

		output, err := command.CombinedOutput()
		if err != nil {
			return "", fmt.Errorf("git %s: %w: %s", arguments[len(arguments)-1], err, output)
		}

		return string(output), nil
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

	if destination != "" {
		if _, err := run("checkout-index", "--all"); err != nil {
			return "", nil, fmt.Errorf("materialize candidate for validation: %w", err)
		}
	}

	return tree, changed, nil
}

func cloneCandidateHistory(ctx context.Context, source, destination, baseSHA string) error {
	clone := exec.CommandContext(ctx, "git", "clone", "--local", "--no-hardlinks", "--no-checkout",
		"--config", "core.hooksPath=/dev/null", "--config", "core.fsmonitor=false", "--", source, destination)

	clone.Env = append(agent.GitEnvironment(), "GIT_ALLOW_PROTOCOL=file")
	if output, err := clone.CombinedOutput(); err != nil {
		return fmt.Errorf("copy pinned Git ancestry: %w: %s", err, output)
	}

	for _, args := range [][]string{{"remote", "remove", "origin"}, {"update-ref", "--no-deref", "HEAD", baseSHA}} {
		command := exec.CommandContext(ctx, "git", args...)
		command.Dir = destination

		command.Env = agent.GitEnvironment()
		if output, err := command.CombinedOutput(); err != nil {
			return fmt.Errorf("seal candidate Git configuration: %w: %s", err, output)
		}
	}

	return nil
}
