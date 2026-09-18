package agent

import (
	"context"
	"encoding/json"
	"errors"
	"fmt"
	"os"
	"os/exec"
	"path/filepath"
	"slices"
	"strconv"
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
	validateProfileErr := validateProfile(input.Profile, input.Task.Purpose)
	if validateProfileErr != nil {
		return Result{}, validateProfileErr
	}

	preflightErr := p.Preflight(ctx)
	if preflightErr != nil {
		return Result{}, preflightErr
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

	validateRepositoryErr := ValidateRepository(runContext, workspace, input.Task.Repository)
	if validateRepositoryErr != nil {
		return Result{}, validateRepositoryErr
	}

	before, err := metadataSnapshot(workspace)
	if err != nil {
		return Result{}, err
	}

	head, err := workspaceGitCommand(runContext, workspace, "rev-parse", "HEAD").Output()
	if err != nil || strings.TrimSpace(string(head)) != input.Task.BaseSHA {
		return Result{}, errCheckoutBaseMismatch
	}

	outputDirectory, err = os.MkdirTemp(outputDirectory, "attempt-")
	if err != nil {
		return Result{}, fmt.Errorf("create trusted attempt output: %w", err)
	}
	// Keep the inherited shared group on files created by the host runner,
	// whose primary group differs from the application's maintenance group.
	chmodErr := os.Chmod(outputDirectory, 0o770|os.ModeSetgid)
	if chmodErr != nil {
		return Result{}, fmt.Errorf("set trusted attempt output permissions: %w", chmodErr)
	}

	providerDirectory, err := os.MkdirTemp(outputDirectory, "provider-")
	if err != nil {
		return Result{}, fmt.Errorf("create isolated provider output: %w", err)
	}

	chmodErr2 := os.Chmod(providerDirectory, 0o770)
	if chmodErr2 != nil {
		return Result{}, fmt.Errorf("set provider output permissions: %w", chmodErr2)
	}

	taskJSON, err := json.Marshal(input.Task)
	if err != nil {
		return Result{}, fmt.Errorf("encode agent task: %w", err)
	}

	writeFileErr := os.WriteFile(filepath.Join(providerDirectory, "task.json"), taskJSON, 0o640)
	if writeFileErr != nil {
		return Result{}, fmt.Errorf("write agent task: %w", writeFileErr)
	}

	name := "maintenance-" + safeName(input.Task.ExecutionID)

	workspaceMode := "rw"
	if input.Task.Purpose == Classify {
		workspaceMode = "ro"
	}

	arguments := []string{
		"run", "--rm", "--name", name, "--read-only", "--cap-drop=all", "--security-opt=no-new-privileges",
		"--network", input.Profile.Network, "--pids-limit", strconv.Itoa(input.Profile.PIDs), "--cpus", input.Profile.CPUs, "--memory", input.Profile.Memory,
		"--tmpfs", "/tmp:rw,noexec,nosuid,nodev,size=1g", "--volume", workspace + ":/workspace:" + workspaceMode + ",Z",
		"--volume", filepath.Join(workspace, ".git") + ":/workspace/.git:ro,Z",
		"--volume", providerDirectory + ":/output:rw,Z", "--workdir", "/workspace",
	}
	for _, credential := range input.Profile.Credentials {
		source, err := filepath.Abs(credential.Source)
		if err != nil || credential.Target == "" || !filepath.IsAbs(credential.Target) {
			return Result{}, errInvalidCredentialPaths
		}

		info, err := os.Lstat(source)
		if err != nil || info.Mode()&os.ModeSymlink != 0 || info.Mode().Perm()&0o077 != 0 {
			return Result{}, errUnsafeCredentialSource
		}

		arguments = append(arguments, "--volume", source+":"+credential.Target+":ro,Z")
	}

	for key, value := range input.Profile.Environment {
		arguments = append(arguments, "--env", key+"="+value)
	}

	arguments = append(arguments, workspaceGitEnvironment()...)
	arguments = append(arguments, "--env", "MAINTENANCE_TASK=/output/task.json", "--env", "MAINTENANCE_OUTPUT=/output", input.Profile.Image)
	arguments = append(arguments, input.Profile.Command...)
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

	validateRepositoryErr2 := ValidateRepository(runContext, workspace, input.Task.Repository)
	if validateRepositoryErr2 != nil {
		return Result{}, validateRepositoryErr2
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
		intent := workspaceGitCommand(runContext, workspace, "add", "--intent-to-add", "--all")

		combinedOutputOutput, combinedOutputErr := intent.CombinedOutput()
		if combinedOutputErr != nil {
			return Result{}, fmt.Errorf("include new files in canonical patch: %w: %s", combinedOutputErr, combinedOutputOutput)
		}

		patchPath := filepath.Join(outputDirectory, "change.patch")

		patch, err := createOutput(outputDirectory, "change.patch")
		if err != nil {
			return Result{}, fmt.Errorf("create canonical agent patch: %w", err)
		}

		diff := workspaceGitCommand(runContext, workspace, "diff", "--no-ext-diff", "--no-textconv", "--binary", "--full-index", input.Task.BaseSHA, "--")
		diff.Stdout, diff.Stderr = patch, patch
		diffErr := diff.Run()

		closeErr := patch.Close()
		if diffErr != nil || closeErr != nil {
			if diffErr != nil {
				diffErr = fmt.Errorf("generate canonical agent patch: %w", diffErr)
			}

			return Result{}, errors.Join(diffErr, closeErr)
		}

		info, err := os.Stat(patchPath)
		if err != nil {
			return Result{}, fmt.Errorf("inspect canonical agent patch: %w", err)
		}

		if info.Size() == 0 {
			removeErr := os.Remove(patchPath)
			if removeErr != nil {
				return Result{}, fmt.Errorf("remove empty canonical agent patch: %w", removeErr)
			}

			return result, nil
		}

		result.PatchPath = patchPath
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
