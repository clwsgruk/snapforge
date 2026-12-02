package agent

import (
	"fmt"
	"os"
	"path/filepath"
	"strconv"
)

// containerArguments defines the container's mount, resource and environment
// policy. Credential sources are checked before the subprocess can start.
func containerArguments(profile Profile, purpose Purpose, workspace, outputDirectory, providerDirectory, name string) ([]string, error) {
	// Map the image's UID/GID 1000 to the runner on private mounts.
	return containerArgumentsWithIdentity(profile, purpose, workspace, outputDirectory, providerDirectory, name, "--userns=keep-id:uid=1000,gid=1000")
}

func containerArgumentsWithIdentity(profile Profile, purpose Purpose, workspace, outputDirectory, providerDirectory, name string, identity ...string) ([]string, error) {
	workspaceMode := "rw"
	if purpose == Classify {
		workspaceMode = "ro"
	}

	arguments := []string{
		"run",
		"--rm",
		"--name", name,
		"--read-only",
		"--cap-drop=all",
		"--security-opt=no-new-privileges",
		"--network", profile.Network,
		"--pids-limit", strconv.Itoa(profile.PIDs),
		"--cpus", profile.CPUs,
		"--memory", profile.Memory,
		"--tmpfs", "/tmp:rw,noexec,nosuid,nodev,size=1g,mode=1777",
		"--volume", workspace + ":/workspace:" + workspaceMode + ",Z",
		"--volume", filepath.Join(workspace, ".git") + ":/workspace/.git:ro,Z",
		"--volume", providerDirectory + ":/output:rw,Z",
		"--workdir", "/workspace",
	}

	if profile.Name == "codex" {
		// Use Codex's system config layer so user config and CLI flags still override the default.
		configPath := filepath.Join(outputDirectory, "codex-config.toml")
		if err := os.WriteFile(configPath, []byte("model_reasoning_effort = \"medium\"\n"), 0o644); err != nil {
			return nil, fmt.Errorf("write Codex defaults: %w", err)
		}

		arguments = append(arguments, "--volume", configPath+":/etc/codex/config.toml:ro,Z")
	}

	if profile.Name == "opencode" {
		arguments = append(arguments, "--pull=never")
		arguments = append(arguments, identity...)
	}

	for _, credential := range profile.Credentials {
		source, err := filepath.Abs(credential.Source)
		if err != nil || credential.Target == "" || !filepath.IsAbs(credential.Target) {
			return nil, errInvalidCredentialPaths
		}

		info, err := os.Lstat(source)
		if err != nil || info.Mode()&os.ModeSymlink != 0 || info.Mode().Perm()&0o077 != 0 {
			return nil, errUnsafeCredentialSource
		}

		arguments = append(arguments, "--volume", source+":"+credential.Target+":ro,Z")
	}

	for key, value := range profile.Environment {
		arguments = append(arguments, "--env", key+"="+value)
	}

	arguments = append(arguments, workspaceGitEnvironment()...)
	arguments = append(arguments, "--env", "MAINTENANCE_TASK=/output/task.json", "--env", "MAINTENANCE_OUTPUT=/output", profile.Image)
	arguments = append(arguments, profile.Command...)

	return arguments, nil
}
