package agent

import (
	"context"
	"errors"
	"fmt"
	"os"
	"os/exec"
	"path/filepath"
	"slices"
	"strings"
	"time"
)

var (
	errPodmanUnavailable      = errors.New("rootless Podman is not installed")
	errRootlessModeRequired   = errors.New("agent runner requires Podman rootless mode under a non-root account")
	errDockerSocketConfigured = errors.New("agent runner refuses a configured Docker socket")
	errOverlappingDirectories = errors.New("workspace and output directories must not overlap")
	errCheckoutBaseMismatch   = errors.New("agent checkout HEAD does not match the recorded base")
	errInvalidCredentialPaths = errors.New("agent credential mounts require absolute source and target paths")
	errUnsafeCredentialSource = errors.New("agent credential sources must exist, not be symlinks, and deny group/world access")
	errChangedGitMetadata     = errors.New("agent changed protected Git metadata")
	errChangedBaseCommit      = errors.New("agent changed the recorded base commit")
	errIncompleteProfile      = errors.New("agent profile requires a name, digest-pinned image, and command")
	errUnsupportedPurpose     = errors.New("agent profile does not support purpose")
	errInvalidProfileLimits   = errors.New("agent profile requires network and positive resource limits")
	errSecretEnvironment      = errors.New("agent profile environment appears secret; use a read-only credential mount")
)

// Podman runs agent profiles with the rootless Podman CLI.
type Podman struct{}

// Preflight verifies the minimum rootless runner contract without changing host state.
func (Podman) Preflight(ctx context.Context) error {
	path, err := exec.LookPath("podman")
	if err != nil {
		return errPodmanUnavailable
	}

	command := exec.CommandContext(ctx, path, "info", "--format", "{{.Host.Security.Rootless}}")

	output, err := command.Output()
	if err != nil {
		return fmt.Errorf("inspect Podman: %w", err)
	}

	if strings.TrimSpace(string(output)) != "true" || os.Geteuid() == 0 {
		return errRootlessModeRequired
	}

	if socket := os.Getenv("DOCKER_HOST"); socket != "" {
		return errDockerSocketConfigured
	}

	return nil
}

// Run executes one provider profile in a bounded, socket-free container.
func (p Podman) Run(ctx context.Context, input RunInput) (Result, error) {
	if err := validateProfile(input.Profile, input.Task.Purpose); err != nil {
		return Result{}, err
	}

	if err := p.Preflight(ctx); err != nil {
		return Result{}, err
	}

	runContext, cancel := context.WithTimeout(ctx, input.Profile.Timeout)
	defer cancel()

	workspace, err := realDirectory(input.Workspace)
	if err != nil {
		return Result{}, fmt.Errorf("workspace: %w", err)
	}

	outputDirectory, err := realDirectory(input.OutputDirectory)
	if err != nil {
		return Result{}, fmt.Errorf("output directory: %w", err)
	}

	if directoryContains(workspace, outputDirectory) || directoryContains(outputDirectory, workspace) {
		return Result{}, errOverlappingDirectories
	}

	if err := ValidateRepository(runContext, workspace, input.Task.Repository); err != nil {
		return Result{}, err
	}

	before, err := metadataSnapshot(workspace)
	if err != nil {
		return Result{}, err
	}

	head, err := workspaceGitCommand(runContext, workspace, "rev-parse", "HEAD").Output()
	if err != nil || strings.TrimSpace(string(head)) != input.Task.BaseSHA {
		return Result{}, errCheckoutBaseMismatch
	}

	outputDirectory, providerDirectory, err := prepareAttemptOutput(outputDirectory, input.Task)
	if err != nil {
		return Result{}, err
	}

	name := "maintenance-" + safeName(input.Task.ExecutionID)

	arguments, err := containerArguments(input.Profile, input.Task.Purpose, workspace, outputDirectory, providerDirectory, name)
	if err != nil {
		return Result{}, err
	}

	command := exec.CommandContext(runContext, "podman", arguments...)

	logFile, err := createOutput(outputDirectory, "execution.log")
	if err != nil {
		return Result{}, fmt.Errorf("create agent log: %w", err)
	}

	command.Stdout, command.Stderr = logFile, logFile
	runErr := command.Run()

	closeErr := logFile.Close()
	if runErr != nil || closeErr != nil {
		cleanupContext, cleanupCancel := context.WithTimeout(context.Background(), 15*time.Second)
		defer cleanupCancel()

		cleanupErr := exec.CommandContext(cleanupContext, "podman", "rm", "--force", "--ignore", name).Run()

		if runErr != nil {
			runErr = fmt.Errorf("run agent container: %w", runErr)
		}

		return Result{}, errors.Join(runErr, closeErr, cleanupErr)
	}

	if err := ValidateRepository(runContext, workspace, input.Task.Repository); err != nil {
		return Result{}, err
	}

	after, err := metadataSnapshot(workspace)
	if err != nil || before != after {
		return Result{}, errChangedGitMetadata
	}

	head, err = workspaceGitCommand(runContext, workspace, "rev-parse", "HEAD").Output()
	if err != nil || strings.TrimSpace(string(head)) != input.Task.BaseSHA {
		return Result{}, errChangedBaseCommit
	}

	result, err := providerResult(providerDirectory)
	if err != nil {
		return Result{}, err
	}

	result.LogPath = filepath.Join(outputDirectory, "execution.log")

	if input.Task.Purpose == Remediate {
		result.PatchPath, err = canonicalPatch(runContext, workspace, input.Task.BaseSHA, outputDirectory)
		if err != nil {
			return Result{}, err
		}
	}

	return result, nil
}

func workspaceGitEnvironment() []string {
	return []string{
		"--env", "GIT_CONFIG_COUNT=1",
		"--env", "GIT_CONFIG_KEY_0=safe.directory",
		"--env", "GIT_CONFIG_VALUE_0=/workspace",
	}
}

func workspaceGitCommand(ctx context.Context, workspace string, arguments ...string) *exec.Cmd {
	arguments = append([]string{"-c", "safe.directory=" + workspace, "-c", "core.hooksPath=/dev/null", "-c", "core.fsmonitor=false", "-c", "core.attributesFile=/dev/null"}, arguments...)
	command := exec.CommandContext(ctx, "git", arguments...)
	command.Dir = workspace
	command.Env = GitEnvironment()

	return command
}

func validateProfile(profile Profile, purpose Purpose) error {
	if profile.Name == "" || profile.Image == "" || !strings.Contains(profile.Image, "@sha256:") || len(profile.Command) == 0 {
		return errIncompleteProfile
	}

	if !slices.Contains(profile.Capabilities, purpose) {
		return fmt.Errorf("%w: %s (%s)", errUnsupportedPurpose, profile.Name, purpose)
	}

	if profile.Network == "" || profile.CPUs == "" || profile.Memory == "" || profile.PIDs <= 0 || profile.Timeout <= 0 {
		return errInvalidProfileLimits
	}

	for key := range profile.Environment {
		upper := strings.ToUpper(key)
		if strings.Contains(upper, "TOKEN") || strings.Contains(upper, "SECRET") || strings.Contains(upper, "PASSWORD") || strings.Contains(upper, "API_KEY") {
			return fmt.Errorf("%w: %s", errSecretEnvironment, key)
		}
	}

	return nil
}

func directoryContains(root, path string) bool {
	relative, err := filepath.Rel(root, path)

	return err == nil && relative != ".." && !strings.HasPrefix(relative, ".."+string(filepath.Separator))
}

func safeName(value string) string {
	var builder strings.Builder

	for _, current := range strings.ToLower(value) {
		if current >= 'a' && current <= 'z' || current >= '0' && current <= '9' || current == '-' {
			builder.WriteRune(current)
		}
	}

	result := strings.Trim(builder.String(), "-")
	if len(result) > 48 {
		result = result[:48]
	}

	return result
}
