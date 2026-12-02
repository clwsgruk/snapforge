package agent

import (
	"context"
	"crypto/rand"
	"encoding/base64"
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
	sandboxLabel     = "com.snapforge.sandbox"
	sandboxStateFile = "agent-sandbox.json"
	sandboxRegistry  = "ghcr.io"
	sandboxAgentRepo = sandboxRegistry + "/clwsgruk/snapforge-agent"
	sandboxKeyFile   = ".agent-provider-key"
	sandboxMirrorACL = "agent-mirror-subnet"
	sandboxCleanup   = 30 * time.Second
)

var (
	sandboxNetworkName   = regexp.MustCompile(`^snapforge-agent-[a-z2-7]{26}$`)
	sandboxDigest        = regexp.MustCompile(`^sha256:[0-9a-f]{64}$`)
	errSandboxDigest     = errors.New("agent image requires the published SHA-256 digest")
	errSandboxState      = errors.New("invalid Docker sandbox state")
	errSandboxRegistry   = errors.New("agent image pull requires scoped GHCR credentials")
	errSandboxWorkDir    = errors.New("sandbox work directory must be private and owned by the runner")
	errSandboxProvider   = errors.New("the repair provider credential is unset")
	errSandboxWorkerPath = errors.New("the provider gateway requires an absolute worker binary path")
)

// SandboxSettings identifies the pulled agent image and its private network endpoints.
type SandboxSettings struct {
	Image, Network, ProviderURL, ProxyURL string
}

type sandboxState struct {
	Image   string  `json:"image"`
	Network string  `json:"network"`
	Purpose Purpose `json:"purpose"`
	workDir string
}

// PrepareSandbox pulls the trusted agent image and sets up network resources.
// Credentials are used only for the pull and are discarded before it returns.
func PrepareSandbox(ctx context.Context, workDir string, purpose Purpose, digest, actor, token string) (SandboxSettings, error) {
	if !sandboxDigest.MatchString(digest) {
		return SandboxSettings{}, errSandboxDigest
	}

	sandbox, err := newSandbox(workDir, purpose, sandboxAgentRepo+"@"+digest)
	if err != nil {
		return SandboxSettings{}, err
	}

	if err := (Docker{}).Preflight(ctx); err != nil {
		return SandboxSettings{}, err
	}

	if err := sandbox.pull(ctx, actor, token); err != nil {
		return SandboxSettings{}, err
	}

	if err := sandbox.persist(); err != nil {
		return SandboxSettings{}, err
	}

	if err := sandbox.prepare(ctx); err != nil {
		return SandboxSettings{}, errors.Join(err, cleanupAfterSetupFailure(ctx, sandbox))
	}

	return SandboxSettings{
		Image: sandbox.Image, Network: sandbox.Network,
		ProviderURL: sandbox.providerURL(), ProxyURL: sandbox.proxyURL(),
	}, nil
}

// StartSandboxProvider launches the gateway using an isolated credential mount.
// An absent classification credential is reported as a typed unavailable status.
func StartSandboxProvider(ctx context.Context, workDir, worker, credential string) (string, error) {
	sandbox, err := loadSandbox(workDir)
	if err != nil {
		return "", err
	}

	if credential == "" && sandbox.Purpose == Classify {
		return "provider-unavailable", nil
	}

	if credential == "" {
		return "", errSandboxProvider
	}

	if err := sandbox.startProvider(ctx, worker, credential); err != nil {
		return "", errors.Join(err, cleanupAfterSetupFailure(ctx, sandbox))
	}

	return "ready", nil
}

// CleanupSandbox removes resources owned by the saved sandbox. An absent state
// indicates there is nothing to remove. A failure retains state for retry.
func CleanupSandbox(ctx context.Context, workDir string) error {
	sandbox, err := loadSandbox(workDir)
	if errors.Is(err, os.ErrNotExist) {
		return nil
	}

	if err != nil {
		return err
	}

	cleanup, cancel := context.WithTimeout(ctx, sandboxCleanup)
	defer cancel()

	return sandbox.cleanupAndForget(cleanup)
}

func newSandbox(workDir string, purpose Purpose, image string) (sandboxState, error) {
	directory, err := sandboxDirectory(workDir)
	if err != nil {
		return sandboxState{}, err
	}

	if purpose != Classify && purpose != Remediate {
		return sandboxState{}, errUnsupportedPurpose
	}

	return sandboxState{
		Image: image, Network: "snapforge-agent-" + strings.ToLower(rand.Text()),
		Purpose: purpose, workDir: directory,
	}, nil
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

func loadSandbox(workDir string) (sandboxState, error) {
	directory, err := sandboxDirectory(workDir)
	if err != nil {
		return sandboxState{}, err
	}

	path := filepath.Join(directory, sandboxStateFile)

	info, err := os.Lstat(path)
	if err != nil {
		return sandboxState{}, fmt.Errorf("inspect sandbox state: %w", err)
	}

	if !info.Mode().IsRegular() || info.Mode().Perm() != 0o600 {
		return sandboxState{}, errSandboxState
	}

	data, err := workerprocess.ReadFile(path, 4096)
	if err != nil {
		return sandboxState{}, fmt.Errorf("read sandbox state: %w", err)
	}

	sandbox := sandboxState{workDir: directory}
	if err := json.Unmarshal(data, &sandbox); err != nil || !sandboxNetworkName.MatchString(sandbox.Network) ||
		(sandbox.Purpose != Classify && sandbox.Purpose != Remediate) || !validSandboxImage(sandbox.Image) {
		return sandboxState{}, errSandboxState
	}

	return sandbox, nil
}

func validSandboxImage(image string) bool {
	digest, found := strings.CutPrefix(image, sandboxAgentRepo+"@")

	return found && sandboxDigest.MatchString(digest)
}

func (s sandboxState) persist() error {
	path := filepath.Join(s.workDir, sandboxStateFile)

	file, err := os.OpenFile(path, os.O_CREATE|os.O_EXCL|os.O_WRONLY, 0o600)
	if err != nil {
		return fmt.Errorf("create sandbox state: %w", err)
	}

	writeErr := json.NewEncoder(file).Encode(s)
	if err := errors.Join(writeErr, file.Close()); err != nil {
		return errors.Join(fmt.Errorf("write sandbox state: %w", err), workerprocess.RemoveFile(path))
	}

	return nil
}

func (s sandboxState) pull(ctx context.Context, actor, token string) (result error) {
	if actor == "" || token == "" || strings.ContainsAny(actor, ":\r\n\x00") {
		return errSandboxRegistry
	}

	config, err := os.MkdirTemp(s.workDir, ".registry-*")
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

	if err := dockerCommandWithConfig(ctx, config, "pull", s.Image).Run(); err != nil {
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

func (s sandboxState) providerURL() string { return "http://provider:8081/api/v1" }

func (s sandboxState) proxyURL() string {
	if s.Purpose == Remediate {
		return "http://mirrors:3128"
	}

	return ""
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

func cleanupAfterSetupFailure(ctx context.Context, sandbox sandboxState) error {
	cleanup, cancel := context.WithTimeout(context.WithoutCancel(ctx), sandboxCleanup)
	defer cancel()

	return sandbox.cleanupAndForget(cleanup)
}
