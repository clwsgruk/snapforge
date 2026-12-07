package agent

import (
	"encoding/csv"
	"os"
	"path/filepath"
	"strings"
	"syscall"
)

// containerArguments defines the container's mount, resource and environment
// policy. The read-only provider key is checked before Docker starts.
func containerArguments(profile Profile, workspace, providerDirectory, name string, readOnlyWorkspace bool) ([]string, error) {
	if err := validateCredentialSource(profile.credentialPath); err != nil {
		return nil, err
	}

	return []string{
		"run",
		"--rm",
		"--name", name,
		"--user", dockerUser(),
		"--pull=never",
		"--log-driver=none", // Capture attached output only in the private attempt log.
		"--read-only",
		"--cap-drop=all",
		"--security-opt=no-new-privileges",
		"--pids-limit", "512",
		"--cpus", "4",
		"--memory", "8g",
		"--tmpfs", "/tmp:rw,noexec,nosuid,nodev,size=1g,mode=1777",
		"--mount", dockerBind(workspace, "/workspace", readOnlyWorkspace),
		"--mount", dockerBind(filepath.Join(workspace, ".git"), "/workspace/.git", true),
		"--mount", dockerBind(providerDirectory, "/output", false),
		"--mount", dockerBind(profile.credentialPath, providerKeyMount, true),
		"--label", agentJobLabel + "=" + agentJobIdentity(filepath.Dir(profile.credentialPath)),
		"--env", "OPENCODE_DISABLE_MODELS_FETCH=1",
		"--env", "GIT_CONFIG_COUNT=1",
		"--env", "GIT_CONFIG_KEY_0=safe.directory",
		"--env", "GIT_CONFIG_VALUE_0=/workspace",
		"--env", "MAINTENANCE_TASK=/output/task.json",
		"--env", "MAINTENANCE_OUTPUT=/output",
		"--workdir", "/workspace",
		profile.image, openCodeEntrypoint,
	}, nil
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

func validateCredentialSource(path string) error {
	info, err := os.Lstat(path)
	if err != nil || !info.Mode().IsRegular() || info.Mode().Perm() != 0o600 || int(info.Sys().(*syscall.Stat_t).Uid) != os.Geteuid() {
		return errUnsafeCredentialSource
	}

	return nil
}
