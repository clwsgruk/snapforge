package agent

import (
	"context"
	"crypto/sha256"
	"encoding/base64"
	"encoding/hex"
	"encoding/json"
	"errors"
	"fmt"
	"os"
	"path/filepath"
	"regexp"
	"strings"
	"syscall"
	"time"

	"github.com/clwsgruk/snapforge/internal/workerprocess"
)

const (
	agentJobLabel    = "com.snapforge.agent-job"
	sandboxRegistry  = "ghcr.io"
	sandboxAgentRepo = sandboxRegistry + "/clwsgruk/snapforge-agent"
	sandboxKeyFile   = ".agent-provider-key"
	providerKeyMount = "/run/agent-credentials/openrouter"
)

var (
	providerKey              = regexp.MustCompile(`^[A-Za-z0-9_-]+$`)
	sandboxDigest            = regexp.MustCompile(`^sha256:[0-9a-f]{64}$`)
	errSandboxDigest         = errors.New("agent image requires the published SHA-256 digest")
	errSandboxRegistry       = errors.New("agent image pull requires scoped GHCR credentials")
	errSandboxWorkDir        = errors.New("agent work directory must be private and owned by the runner")
	errSandboxCredentialBody = errors.New("OpenRouter credential must contain one token")
)

// PullImage pulls the fixed GHCR image by digest using temporary registry auth.
func PullImage(ctx context.Context, workDir, digest, actor, token string) (string, error) {
	if !sandboxDigest.MatchString(digest) {
		return "", errSandboxDigest
	}

	directory, err := sandboxDirectory(workDir)
	if err != nil {
		return "", err
	}

	if err := (Docker{}).Preflight(ctx); err != nil {
		return "", err
	}

	image := sandboxAgentRepo + "@" + digest
	if err := pullAgentImage(ctx, directory, image, actor, token); err != nil {
		return "", err
	}

	return image, nil
}

// PrepareCredential writes the job's OpenRouter key as a private file. Its
// owner is the same non-root UID the Docker runner uses inside the container.
func PrepareCredential(workDir, credential string) (bool, error) {
	directory, err := sandboxDirectory(workDir)
	if err != nil {
		return false, err
	}

	if credential == "" {
		return false, nil
	}

	key := strings.TrimSpace(credential)
	if len(key) > 4096 || !providerKey.MatchString(key) {
		return false, errSandboxCredentialBody
	}

	if err := createSandboxFile(filepath.Join(directory, sandboxKeyFile), key); err != nil {
		return false, fmt.Errorf("write the private provider credential: %w", err)
	}

	return true, nil
}

// Cleanup removes containers for this private job and removes the provider key.
func Cleanup(ctx context.Context, workDir string) error {
	directory, err := sandboxDirectory(workDir)
	if errors.Is(err, os.ErrNotExist) {
		return nil
	}

	if err != nil {
		return err
	}

	cleanup, cancel := context.WithTimeout(context.WithoutCancel(ctx), 30*time.Second)
	defer cancel()

	return errors.Join(cleanupJobContainers(cleanup, directory), workerprocess.RemoveFile(filepath.Join(directory, sandboxKeyFile)))
}

func agentJobIdentity(directory string) string {
	identity := sha256.Sum256([]byte(directory))

	return hex.EncodeToString(identity[:12])
}

func cleanupJobContainers(ctx context.Context, directory string) error {
	output, err := dockerCommand(ctx, "container", "ls", "--all", "--quiet", "--filter",
		"label="+agentJobLabel+"="+agentJobIdentity(directory)).Output()
	if err != nil {
		return fmt.Errorf("list job agent containers: %w", err)
	}

	ids := strings.Fields(string(output))
	if len(ids) == 0 {
		return nil
	}

	if err := dockerCommand(ctx, append([]string{"container", "rm", "--force"}, ids...)...).Run(); err != nil {
		return fmt.Errorf("remove job agent containers: %w", err)
	}

	return nil
}

func sandboxDirectory(workDir string) (string, error) {
	if _, err := os.Lstat(workDir); err != nil {
		return "", fmt.Errorf("inspect sandbox work directory: %w", err)
	}

	directory, err := realDirectory(workDir)
	if err != nil {
		return "", err
	}

	info, err := os.Lstat(directory)
	if err != nil {
		return "", fmt.Errorf("inspect sandbox work directory: %w", err)
	}

	owner, valid := info.Sys().(*syscall.Stat_t)
	if !valid || int(owner.Uid) != os.Geteuid() || info.Mode().Perm() != 0o700 {
		return "", errSandboxWorkDir
	}

	return directory, nil
}

func pullAgentImage(ctx context.Context, workDir, image, actor, token string) (result error) {
	if actor == "" || token == "" || strings.ContainsAny(actor, ":\r\n\x00") {
		return errSandboxRegistry
	}

	config, err := os.MkdirTemp(workDir, ".registry-*")
	if err != nil {
		return fmt.Errorf("create private registry configuration: %w", err)
	}

	// Only config.json is written in this private directory.
	defer func() {
		result = errors.Join(result, workerprocess.RemoveFile(filepath.Join(config, "config.json")), os.Remove(config))
	}()

	// Writing a temporary auth file avoids Docker login's autodiscovery of host
	// credential helpers and keeps the token out of command arguments.
	auth := base64.StdEncoding.EncodeToString([]byte(actor + ":" + token))
	settings := map[string]any{"auths": map[string]any{sandboxRegistry: map[string]string{"auth": auth}}}

	if err := writeSandboxAuth(filepath.Join(config, "config.json"), settings); err != nil {
		return err
	}

	if err := dockerCommandWithConfig(ctx, config, "pull", image).Run(); err != nil {
		return fmt.Errorf("pull pinned agent image: %w", err)
	}

	return nil
}

func writeSandboxAuth(path string, settings map[string]any) error {
	file, err := os.OpenFile(path, os.O_CREATE|os.O_EXCL|os.O_WRONLY, 0o600)
	if err != nil {
		return fmt.Errorf("create registry auth file: %w", err)
	}

	if err := errors.Join(json.NewEncoder(file).Encode(settings), file.Close()); err != nil {
		return fmt.Errorf("write registry auth file: %w", err)
	}

	return nil
}

func createSandboxFile(path, text string) error {
	file, err := os.OpenFile(path, os.O_CREATE|os.O_EXCL|os.O_WRONLY, 0o600)
	if err != nil {
		return err
	}

	_, writeErr := file.WriteString(text)
	if err := errors.Join(writeErr, file.Close()); err != nil {
		return errors.Join(err, workerprocess.RemoveFile(path))
	}

	return nil
}
