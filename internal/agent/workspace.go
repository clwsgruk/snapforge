package agent

import (
	"context"
	"crypto/sha256"
	"errors"
	"fmt"
	"os"
	"os/exec"
	"path/filepath"
	"regexp"
	"strings"
	"unicode"
)

var (
	errInvalidRepository           = errors.New("agent repository must be a GitHub owner/name identifier")
	errCheckoutOriginMismatch      = errors.New("agent checkout origin does not match the requested repository")
	errInvalidGitDirectory         = errors.New("agent checkout requires a real Git metadata directory")
	errUnsupportedGitConfiguration = errors.New("agent checkout contains unsupported Git configuration")
	errActiveGitHook               = errors.New("agent checkout contains active Git hook")
	errUnsupportedGitMetadata      = errors.New("agent checkout contains unsupported Git metadata")
)

var repositoryPattern = regexp.MustCompile(`^[A-Za-z0-9][A-Za-z0-9-]*/[A-Za-z0-9_.-]+$`)

// RepositoryURL returns the canonical public GitHub clone URL for an owner/name
// identifier. It rejects paths, options, credentials and transport-helper syntax.
func RepositoryURL(repository string) (string, error) {
	_, name, _ := strings.Cut(repository, "/")
	if !repositoryPattern.MatchString(repository) || name == "." || name == ".." {
		return "", errInvalidRepository
	}

	return "https://github.com/" + repository + ".git", nil
}

// ValidateRepository verifies both the Git safety contract and the exact origin
// binding before cached workspaces can fetch or lazily hydrate missing objects.
func ValidateRepository(ctx context.Context, workspace, repository string) error {
	expected, err := RepositoryURL(repository)
	if err != nil {
		return err
	}

	validateWorkspaceErr := ValidateWorkspace(ctx, workspace)
	if validateWorkspaceErr != nil {
		return validateWorkspaceErr
	}

	command := exec.CommandContext(ctx, "git", "config", "--file", filepath.Join(workspace, ".git/config"), "--no-includes", "--get", "remote.origin.url")
	command.Env = GitEnvironment()

	value, err := command.Output()
	if err != nil || string(value) != expected+"\n" {
		return errCheckoutOriginMismatch
	}

	return nil
}

// ValidateWorkspace rejects executable Git configuration and mutable metadata
// indirection before the host operates on an agent checkout. Missing metadata is
// an error; ordinary repositories, not linked worktrees, are required.
func ValidateWorkspace(ctx context.Context, workspace string) error {
	metadata := filepath.Join(workspace, ".git")

	info, err := os.Lstat(metadata)
	if err != nil || !info.IsDir() || info.Mode()&os.ModeSymlink != 0 {
		return errInvalidGitDirectory
	}

	root, err := os.OpenRoot(metadata)
	if err != nil {
		return fmt.Errorf("open Git metadata: %w", err)
	}

	defer func() { _ = root.Close() }() // All metadata reads complete before return.

	for _, name := range []string{"config", "HEAD"} {
		_, readRegularErr := readRegular(root, name, 1<<20)
		if readRegularErr != nil {
			return fmt.Errorf("inspect Git %s: %w", name, readRegularErr)
		}
	}

	command := exec.CommandContext(ctx, "git", "config", "--file", filepath.Join(metadata, "config"), "--no-includes", "--null", "--list")
	command.Env = GitEnvironment()

	output, err := command.Output()
	if err != nil {
		return fmt.Errorf("inspect local Git configuration: %w", err)
	}

	seen := map[string]bool{}

	for entry := range strings.SplitSeq(string(output), "\x00") {
		if entry == "" {
			continue
		}

		key, value, _ := strings.Cut(entry, "\n")
		if seen[key] || !safeGitSetting(key, value) {
			return fmt.Errorf("%w %q", errUnsupportedGitConfiguration, key)
		}

		seen[key] = true
	}
	// Git commands run with hooks disabled, but reject injected hooks as well so
	// a future host operation cannot accidentally reactivate one.
	entries, err := os.ReadDir(filepath.Join(metadata, "hooks"))
	if err != nil && !errors.Is(err, os.ErrNotExist) {
		return fmt.Errorf("inspect Git hooks: %w", err)
	}

	for _, entry := range entries {
		if !strings.HasSuffix(entry.Name(), ".sample") {
			return fmt.Errorf("%w %q", errActiveGitHook, entry.Name())
		}
	}

	for _, name := range []string{"commondir", "objects/info/alternates", "objects/info/http-alternates", "info/grafts"} {
		_, lstatErr := root.Lstat(name)
		if !errors.Is(lstatErr, os.ErrNotExist) {
			return fmt.Errorf("%w %q", errUnsupportedGitMetadata, name)
		}
	}

	return nil
}

func safeGitSetting(key, value string) bool {
	switch key {
	case "core.repositoryformatversion":
		return value == "0" || value == "1"
	case "core.bare":
		return value == "false"
	case "core.filemode", "core.logallrefupdates", "core.ignorecase", "core.precomposeunicode", "remote.origin.promisor":
		return value == "true" || value == "false"
	case "remote.origin.fetch":
		return value == "+refs/heads/*:refs/remotes/origin/*"
	case "remote.origin.partialclonefilter":
		return value == "blob:none"
	case "remote.origin.url":
		repository := strings.TrimSuffix(strings.TrimPrefix(value, "https://github.com/"), ".git")
		expected, err := RepositoryURL(repository)

		return err == nil && value == expected
	}

	if strings.HasPrefix(key, "branch.") {
		if strings.HasSuffix(key, ".remote") {
			return value == "origin"
		}

		if strings.HasSuffix(key, ".merge") {
			return strings.HasPrefix(value, "refs/heads/") && len(value) > len("refs/heads/") && strings.IndexFunc(value, unicode.IsControl) == -1
		}
	}

	return false
}

// GitEnvironment returns the host environment for maintenance checkout commands.
// It removes inherited Git overrides, disables global/system configuration and
// replacement objects, forbids interactive credentials, and permits only HTTPS
// transport. Callers must separately validate local repository configuration.
// This environment is for host Git processes, never agent containers.
func GitEnvironment() []string {
	environment := make([]string, 0, len(os.Environ())+3)
	for _, value := range os.Environ() {
		if !strings.HasPrefix(value, "GIT_") {
			environment = append(environment, value)
		}
	}

	return append(environment, "GIT_CONFIG_NOSYSTEM=1", "GIT_CONFIG_GLOBAL=/dev/null", "GIT_TERMINAL_PROMPT=0", "GIT_NO_REPLACE_OBJECTS=1", "GIT_ALLOW_PROTOCOL=https")
}

func metadataSnapshot(workspace string) ([32]byte, error) {
	root, err := os.OpenRoot(filepath.Join(workspace, ".git"))
	if err != nil {
		return [32]byte{}, fmt.Errorf("open checkout metadata: %w", err)
	}
	defer func() { _ = root.Close() }() // Hashing has already consumed the files.

	hash := sha256.New()

	for _, name := range []string{"HEAD", "config", "index", "packed-refs"} {
		data, err := readRegular(root, name, 64<<20)
		if errors.Is(err, os.ErrNotExist) && (name == "index" || name == "packed-refs") {
			continue
		}

		if err != nil {
			return [32]byte{}, fmt.Errorf("snapshot Git %s: %w", name, err)
		}

		_, _ = hash.Write([]byte(name + "\x00")) // Hash writes cannot fail.
		_, _ = hash.Write(data)
	}

	return [32]byte(hash.Sum(nil)), nil
}
