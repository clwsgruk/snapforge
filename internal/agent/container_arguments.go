package agent

import (
	"encoding/csv"
	"fmt"
	"os"
	"path/filepath"
	"strconv"
	"strings"
	"syscall"
)

// containerArguments defines the container's mount, resource and environment
// policy. Credential sources are checked before the subprocess can start.
func containerArguments(profile Profile, purpose Purpose, workspace, outputDirectory, providerDirectory, name string) ([]string, error) {
	arguments := []string{
		"run",
		"--rm",
		"--name", name,
		"--user", dockerUser(),
		"--pull=never",
		"--log-driver=none", // Capture attached output only in the private attempt log.
		"--read-only",
		"--cap-drop=all",
		"--security-opt=no-new-privileges",
		"--pids-limit", strconv.Itoa(profile.PIDs),
		"--cpus", profile.CPUs,
		"--memory", profile.Memory,
		"--tmpfs", "/tmp:rw,noexec,nosuid,nodev,size=1g,mode=1777",
		"--mount", dockerBind(workspace, "/workspace", purpose == Classify),
		"--mount", dockerBind(filepath.Join(workspace, ".git"), "/workspace/.git", true),
		"--mount", dockerBind(providerDirectory, "/output", false),
		"--workdir", "/workspace",
	}

	if profile.Name == "codex" {
		// Use Codex's system config layer so user config and CLI flags still override the default.
		configPath := filepath.Join(outputDirectory, "codex-config.toml")
		if err := os.WriteFile(configPath, []byte("model_reasoning_effort = \"medium\"\n"), 0o644); err != nil {
			return nil, fmt.Errorf("write Codex defaults: %w", err)
		}

		arguments = append(arguments, "--mount", dockerBind(configPath, "/etc/codex/config.toml", true))
	}

	for _, credential := range profile.Credentials {
		source, err := filepath.Abs(credential.Source)
		if err != nil || credential.Target == "" || !filepath.IsAbs(credential.Target) {
			return nil, errInvalidCredentialPaths
		}

		info, err := os.Lstat(source)
		if err != nil || !info.Mode().IsRegular() || info.Mode().Perm() != 0o600 || int(info.Sys().(*syscall.Stat_t).Uid) != os.Geteuid() {
			return nil, errUnsafeCredentialSource
		}

		arguments = append(arguments, "--mount", dockerBind(source, credential.Target, true))
		if credential.Target == providerKeyMount {
			arguments = append(arguments, "--label", agentJobLabel+"="+agentJobIdentity(filepath.Dir(source)))
		}
	}

	for key, value := range profile.Environment {
		arguments = append(arguments, "--env", key+"="+value)
	}

	arguments = append(arguments, workspaceGitEnvironment()...)
	arguments = append(arguments, "--env", "MAINTENANCE_TASK=/output/task.json", "--env", "MAINTENANCE_OUTPUT=/output", profile.Image)
	arguments = append(arguments, profile.Command...)

	return arguments, nil
}

func dockerBind(source, target string, readOnly bool) string {
	fields := []string{"type=bind", "src=" + source, "dst=" + target}
	if readOnly {
		fields = append(fields, "readonly")
	}

	var argument strings.Builder

	writer := csv.NewWriter(&argument)

	// A strings.Builder accepts every write.
	_ = writer.Write(fields)
	writer.Flush()

	return strings.TrimSuffix(argument.String(), "\n")
}
