package agent

import (
	"context"
	"crypto/sha256"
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
	errDockerUnavailable      = errors.New("Docker is not installed")
	errDockerHostRequired     = errors.New("agent runner requires a local Linux Docker daemon")
	errNonRootUserRequired    = errors.New("agent runner requires a non-root host user and group")
	errIsolatedNetwork        = errors.New("agent runner requires an isolated IPv4-only Docker bridge")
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

const localDockerSocket = "unix:///var/run/docker.sock"

// Docker runs agent profiles on the hosted runner's local Docker daemon.
type Docker struct{}

// Preflight verifies the runner's local Docker daemon and non-root identity.
func (Docker) Preflight(ctx context.Context) error {
	if os.Geteuid() == 0 || os.Getegid() == 0 {
		return errNonRootUserRequired
	}

	if _, err := exec.LookPath("docker"); err != nil {
		return errDockerUnavailable
	}

	command := dockerCommand(ctx, "info", "--format", "{{.OSType}}")

	output, err := command.Output()
	if err != nil {
		return fmt.Errorf("inspect local Docker daemon: %w", err)
	}

	if strings.TrimSpace(string(output)) != "linux" {
		return errDockerHostRequired
	}

	return nil
}

// verifyDockerNetwork rejects default bridges and host-side bridge reachability
// before a container can attach a private checkout.
func verifyDockerNetwork(ctx context.Context, name string) error {
	const format = `{{.Driver}} {{.Internal}} {{.EnableIPv6}} {{index .Options "com.docker.network.bridge.gateway_mode_ipv4"}} {{index .Labels "` + sandboxLabel + `"}}`

	command := dockerCommand(ctx, "network", "inspect", "--format", format, "--", name)

	output, err := command.Output()
	if err != nil {
		return fmt.Errorf("inspect agent network: %w", err)
	}

	if strings.TrimSpace(string(output)) != "bridge true false isolated "+name {
		return errIsolatedNetwork
	}

	return nil
}

// Run executes one provider profile in a bounded, socket-free container.
func (d Docker) Run(ctx context.Context, input RunInput) (Result, error) {
	started := time.Now()

	if err := validateProfile(input.Profile, input.Task.Purpose); err != nil {
		return Result{}, err
	}

	runContext, cancel := context.WithTimeout(ctx, input.Profile.Timeout)
	defer cancel()

	if err := d.Preflight(runContext); err != nil {
		return Result{}, err
	}

	if err := verifyDockerNetwork(runContext, input.Profile.Network); err != nil {
		return Result{}, err
	}

	workspace, outputDirectory, err := agentDirectories(input)
	if err != nil {
		return Result{}, err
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

	if err := runAgentContainer(runContext, input, workspace, outputDirectory, providerDirectory); err != nil {
		return Result{}, err
	}

	result, err := collectAgentOutput(runContext, input.Task, workspace, outputDirectory, providerDirectory, before)
	if err != nil {
		return Result{}, err
	}

	result.RunnerSeconds = int64(time.Since(started) / time.Second)

	return result, nil
}

func agentDirectories(input RunInput) (string, string, error) {
	workspace, err := realDirectory(input.Workspace)
	if err != nil {
		return "", "", fmt.Errorf("workspace: %w", err)
	}

	outputDirectory, err := realDirectory(input.OutputDirectory)
	if err != nil {
		return "", "", fmt.Errorf("output directory: %w", err)
	}

	if directoryContains(workspace, outputDirectory) || directoryContains(outputDirectory, workspace) {
		return "", "", errOverlappingDirectories
	}

	return workspace, outputDirectory, nil
}

func runAgentContainer(ctx context.Context, input RunInput, workspace, outputDirectory, providerDirectory string) error {
	// Use the fresh attempt directory to avoid collisions on retries and concurrent jobs.
	identity := sha256.Sum256([]byte(outputDirectory))
	name := fmt.Sprintf("snapforge-agent-attempt-%x", identity[:12])

	arguments, err := containerArguments(input.Profile, input.Task.Purpose, workspace, outputDirectory, providerDirectory, name)
	if err != nil {
		return err
	}

	logFile, err := createOutput(outputDirectory, "execution.log")
	if err != nil {
		return fmt.Errorf("create agent log: %w", err)
	}

	command := dockerCommand(ctx, arguments...)
	command.Stdout, command.Stderr = logFile, logFile

	runErr := command.Run()

	closeErr := logFile.Close()
	if runErr == nil && closeErr == nil {
		return nil
	}

	if runErr != nil {
		runErr = fmt.Errorf("run agent container: %w", runErr)
	}

	return errors.Join(runErr, closeErr, removeAgentContainer(ctx, name))
}

func removeAgentContainer(ctx context.Context, name string) error {
	cleanup, cancel := context.WithTimeout(context.WithoutCancel(ctx), 15*time.Second)
	defer cancel()

	// The auto-remove container may already have exited before cleanup starts.
	output, err := dockerCommand(cleanup, "container", "rm", "--force", name).CombinedOutput()
	if err != nil && !strings.Contains(string(output), "No such container: "+name) {
		return fmt.Errorf("remove failed agent container: %w", err)
	}

	return nil
}

func collectAgentOutput(ctx context.Context, task Task, workspace, outputDirectory, providerDirectory string, before [32]byte) (Result, error) {
	if err := ValidateRepository(ctx, workspace, task.Repository); err != nil {
		return Result{}, err
	}

	after, err := metadataSnapshot(workspace)
	if err != nil || before != after {
		return Result{}, errChangedGitMetadata
	}

	head, err := workspaceGitCommand(ctx, workspace, "rev-parse", "HEAD").Output()
	if err != nil || strings.TrimSpace(string(head)) != task.BaseSHA {
		return Result{}, errChangedBaseCommit
	}

	result, err := providerResult(providerDirectory)
	if err != nil {
		return Result{}, err
	}

	result.LogPath = filepath.Join(outputDirectory, "execution.log")

	if task.Purpose == Remediate {
		result.PatchPath, err = canonicalPatch(ctx, workspace, task.BaseSHA, outputDirectory)
		if err != nil {
			return Result{}, err
		}
	}

	return result, nil
}

func dockerCommand(ctx context.Context, arguments ...string) *exec.Cmd {
	// A Linux procfs directory cannot contain user-supplied client configuration.
	return dockerCommandWithConfig(ctx, "/proc/self", arguments...)
}

func dockerCommandWithConfig(ctx context.Context, config string, arguments ...string) *exec.Cmd {
	arguments = append([]string{"--config", config, "--host", localDockerSocket}, arguments...)
	command := exec.CommandContext(ctx, "docker", arguments...)
	command.Env = dockerEnvironment()

	return command
}

func dockerUser() string {
	return fmt.Sprintf("%d:%d", os.Geteuid(), os.Getegid())
}

// dockerEnvironment keeps ambient client settings and job credentials out of
// the local Docker CLI. Each container's own environment is set explicitly.
func dockerEnvironment() []string {
	allowed := map[string]bool{
		"PATH": true, "HOME": true, "USER": true, "LOGNAME": true, "SHELL": true,
		"LANG": true, "LC_ALL": true, "XDG_RUNTIME_DIR": true, "TMPDIR": true,
	}
	environment := make([]string, 0, len(allowed))

	for _, value := range os.Environ() {
		name, _, _ := strings.Cut(value, "=")
		if allowed[name] || strings.HasPrefix(name, "SNAPFORGE_TEST_") {
			environment = append(environment, value)
		}
	}

	return environment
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
