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
	"strings"
	"time"
)

// Podman runs agent profiles with the rootless Podman CLI.
type Podman struct{}

// Preflight verifies the minimum rootless runner contract without changing host state.
func (Podman) Preflight(ctx context.Context) error {
	path, err := exec.LookPath("podman")
	if err != nil {
		return errors.New("rootless Podman is not installed")
	}
	command := exec.CommandContext(ctx, path, "info", "--format", "{{.Host.Security.Rootless}}")
	output, err := command.Output()
	if err != nil {
		return fmt.Errorf("inspect Podman: %w", err)
	}
	if strings.TrimSpace(string(output)) != "true" || os.Geteuid() == 0 {
		return errors.New("agent runner requires Podman rootless mode under a non-root account")
	}
	if socket := os.Getenv("DOCKER_HOST"); socket != "" {
		return errors.New("agent runner refuses a configured Docker socket")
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
	workspace, err := safeDirectory(input.Workspace)
	if err != nil {
		return Result{}, fmt.Errorf("workspace: %w", err)
	}
	outputDirectory, err := safeDirectory(input.OutputDirectory)
	if err != nil {
		return Result{}, fmt.Errorf("output directory: %w", err)
	}
	taskJSON, err := json.Marshal(input.Task)
	if err != nil {
		return Result{}, fmt.Errorf("encode agent task: %w", err)
	}
	if err := os.WriteFile(filepath.Join(outputDirectory, "task.json"), taskJSON, 0o640); err != nil {
		return Result{}, fmt.Errorf("write agent task: %w", err)
	}
	name := "maintenance-" + safeName(input.Task.ExecutionID)
	workspaceMode := "rw"
	if input.Task.Purpose == Classify {
		workspaceMode = "ro"
	}
	arguments := []string{
		"run", "--rm", "--name", name, "--read-only", "--cap-drop=all", "--security-opt=no-new-privileges",
		"--network", input.Profile.Network, "--pids-limit", fmt.Sprint(input.Profile.PIDs), "--cpus", input.Profile.CPUs, "--memory", input.Profile.Memory,
		"--tmpfs", "/tmp:rw,noexec,nosuid,nodev,size=1g", "--volume", workspace + ":/workspace:" + workspaceMode + ",Z",
		"--volume", outputDirectory + ":/output:rw,Z", "--workdir", "/workspace",
	}
	for _, credential := range input.Profile.Credentials {
		source, err := filepath.Abs(credential.Source)
		if err != nil || credential.Target == "" || !filepath.IsAbs(credential.Target) {
			return Result{}, errors.New("agent credential mounts require absolute source and target paths")
		}
		info, err := os.Lstat(source)
		if err != nil || info.Mode()&os.ModeSymlink != 0 || info.Mode().Perm()&0o077 != 0 {
			return Result{}, errors.New("agent credential sources must exist, not be symlinks, and deny group/world access")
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
	logFile, err := os.OpenFile(filepath.Join(outputDirectory, "execution.log"), os.O_CREATE|os.O_WRONLY|os.O_TRUNC, 0o640)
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
	data, err := os.ReadFile(filepath.Join(outputDirectory, "result.json"))
	if err != nil {
		return Result{}, fmt.Errorf("read agent result: %w", err)
	}
	var result Result
	if err := json.Unmarshal(data, &result); err != nil {
		return Result{}, fmt.Errorf("decode agent result: %w", err)
	}
	result.LogPath = filepath.Join(outputDirectory, "execution.log")
	if input.Task.Purpose == Remediate {
		intent := workspaceGitCommand(runContext, workspace, "add", "--intent-to-add", "--all")
		if output, err := intent.CombinedOutput(); err != nil {
			return Result{}, fmt.Errorf("include new files in canonical patch: %w: %s", err, output)
		}
		patchPath := filepath.Join(outputDirectory, "change.patch")
		patch, err := os.OpenFile(patchPath, os.O_CREATE|os.O_WRONLY|os.O_TRUNC, 0o640)
		if err != nil {
			return Result{}, fmt.Errorf("create canonical agent patch: %w", err)
		}
		diff := workspaceGitCommand(runContext, workspace, "diff", "--binary", "--full-index", "HEAD", "--")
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
			if err := os.Remove(patchPath); err != nil {
				return Result{}, fmt.Errorf("remove empty canonical agent patch: %w", err)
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
	arguments = append([]string{"-c", "safe.directory=" + workspace}, arguments...)
	command := exec.CommandContext(ctx, "git", arguments...)
	command.Dir = workspace
	return command
}

func validateProfile(profile Profile, purpose Purpose) error {
	if profile.Name == "" || profile.Image == "" || !strings.Contains(profile.Image, "@sha256:") || len(profile.Command) == 0 {
		return errors.New("agent profile requires a name, digest-pinned image, and command")
	}
	if !slices.Contains(profile.Capabilities, purpose) {
		return fmt.Errorf("agent profile %s does not support %s", profile.Name, purpose)
	}
	if profile.Network == "" || profile.CPUs == "" || profile.Memory == "" || profile.PIDs <= 0 || profile.Timeout <= 0 {
		return errors.New("agent profile requires network and positive resource limits")
	}
	for key := range profile.Environment {
		upper := strings.ToUpper(key)
		if strings.Contains(upper, "TOKEN") || strings.Contains(upper, "SECRET") || strings.Contains(upper, "PASSWORD") || strings.Contains(upper, "API_KEY") {
			return fmt.Errorf("agent profile environment %s appears secret; use a read-only credential mount", key)
		}
	}
	return nil
}

func safeDirectory(path string) (string, error) {
	absolute, err := filepath.Abs(path)
	if err != nil {
		return "", err
	}
	info, err := os.Stat(absolute)
	if err != nil || !info.IsDir() {
		return "", errors.New("path must identify an existing directory")
	}
	return absolute, nil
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
