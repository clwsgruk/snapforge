package agent

import (
	"context"
	"crypto/sha256"
	"encoding/hex"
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
	sandboxKeyFile   = ".agent-provider-key"
	providerKeyMount = "/run/agent-credentials/openrouter"
)

var (
	providerKey              = regexp.MustCompile(`^[A-Za-z0-9_-]+$`)
	errSandboxWorkDir        = errors.New("agent work directory must be private and owned by the runner")
	errSandboxCredentialBody = errors.New("OpenRouter credential must contain one token")
)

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
