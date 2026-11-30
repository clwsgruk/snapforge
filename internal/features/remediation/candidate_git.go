package remediation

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

var errInvalidCandidateTree = errors.New("invalid candidate tree ID")

func prepareCandidateTree(ctx context.Context, request RepairRequest, iteration int, result Result) (candidateInput, string, error) {
	patch, err := readCandidatePatch(result.PatchPath)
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
		Patch: patch, PatchDigest: digestBytes(patch),
	}, workspace, nil
}

func removeCandidateWorktree(workspace string) {
	_ = os.RemoveAll(filepath.Dir(workspace)) // Disposable private directory, with no external consumers.
}

// candidateTreeAndPaths applies the host-derived patch to a temporary index at
// the recorded base. A nonempty destination receives exactly the index's files,
// excluding the agent's transient files, working edits and Git metadata.
func candidateTreeAndPaths(ctx context.Context, workspace, baseSHA, patchPath, destination string) (string, []string, error) {
	temporary, err := os.MkdirTemp(filepath.Dir(patchPath), ".candidate-index-")
	if err != nil {
		return "", nil, err
	}
	defer func() { _ = os.RemoveAll(temporary) }() // The verified tree is already stored in Git objects.

	environment := append(agent.GitEnvironment(), "GIT_INDEX_FILE="+filepath.Join(temporary, "index"))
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
		if _, err := run("checkout-index", "--all", "--prefix="+destination+string(os.PathSeparator)); err != nil {
			return "", nil, fmt.Errorf("materialize candidate for validation: %w", err)
		}
	}

	return tree, changed, nil
}
