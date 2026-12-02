package agent

import (
	"context"
	"errors"
	"fmt"
	"net/netip"
	"os/exec"
	"path/filepath"
	"strings"
	"time"
	"unicode"

	"github.com/clwsgruk/snapforge/internal/operation"
	"github.com/clwsgruk/snapforge/internal/workerprocess"
)

var (
	errSandboxSubnet         = errors.New("Docker isolated network requires an IPv4 subnet")
	errMirrorProbeResponse   = errors.New("repair mirror did not enforce its allowlist")
	errSandboxCredentialBody = errors.New("OpenRouter credential must contain a single token")
)

func (s sandboxState) prepare(ctx context.Context) error {
	label := sandboxLabel + "=" + s.Network
	if _, err := sandboxDockerOutput(ctx, "network", "create", "--driver", "bridge", "--internal", "--ipv6=false",
		"--opt", "com.docker.network.bridge.gateway_mode_ipv4=isolated", "--label", label, s.Network); err != nil {
		return fmt.Errorf("create the isolated agent network: %w", err)
	}

	if _, err := sandboxDockerOutput(ctx, "network", "create", "--driver", "bridge", "--ipv6=false",
		"--label", label, s.egressNetwork()); err != nil {
		return fmt.Errorf("create the sidecar egress network: %w", err)
	}

	if s.Purpose == Remediate {
		return s.startMirrors(ctx)
	}

	return nil
}

func (s sandboxState) egressNetwork() string { return s.Network + "-egress" }

func (s sandboxState) startMirrors(ctx context.Context) error {
	rawSubnet, err := sandboxDockerOutput(ctx, "network", "inspect", "--format", "{{(index .IPAM.Config 0).Subnet}}", s.Network)
	if err != nil {
		return fmt.Errorf("inspect the isolated agent subnet: %w", err)
	}

	subnet, err := netip.ParsePrefix(rawSubnet)
	if err != nil || !subnet.Addr().Is4() {
		return errSandboxSubnet
	}

	// The mount must survive while the mirror runs because Squid can reload its
	// policy. It contains only the private bridge CIDR.
	config := filepath.Join(s.workDir, sandboxMirrorACL)
	if err := createSandboxFile(config, subnet.String()+"\n"); err != nil {
		return fmt.Errorf("write the mirror subnet: %w", err)
	}

	options := []string{
		"--mount", dockerBind(config, "/tmp/snapforge-mirror-subnet", true),
		"--entrypoint", "/usr/sbin/squid",
	}

	if err := s.startSidecar(ctx, "mirrors", options, "-N", "-f", "/etc/squid/snapforge.conf"); err != nil {
		return err
	}

	status, err := s.probe(ctx, "mirrors", "--proxy", s.proxyURL(), "--noproxy", "",
		"--output", "/dev/null", "--write-out", "%{http_code}", "http://snapforge.invalid/")
	if err != nil {
		return err
	}

	if status != "403" {
		return errMirrorProbeResponse
	}

	return nil
}

func (s sandboxState) startProvider(ctx context.Context, worker, credential string) error {
	if !filepath.IsAbs(worker) {
		return errSandboxWorkerPath
	}

	key := strings.TrimSpace(credential)
	if key == "" || len(key) > 4096 || strings.ContainsRune(key, '\x00') || strings.ContainsFunc(key, unicode.IsSpace) {
		return errSandboxCredentialBody
	}

	path := filepath.Join(s.workDir, sandboxKeyFile)
	if err := createSandboxFile(path, key); err != nil {
		return fmt.Errorf("write the private provider credential: %w", err)
	}

	options := []string{
		"--mount", dockerBind(path, "/run/provider-key", true),
		"--mount", dockerBind(worker, "/usr/local/bin/snapforge", true),
		"--entrypoint", "/usr/local/bin/snapforge",
	}
	launchErr := s.startSidecar(ctx, "provider", options,
		"serve-gateway", "--listen=0.0.0.0:8081", "--credential=/run/provider-key")

	// The gateway retains its existing mount after the host name is unlinked.
	if err := errors.Join(launchErr, workerprocess.RemoveFile(path)); err != nil {
		return err
	}

	_, err := s.probe(ctx, "provider", "--fail", "--noproxy", "*", "http://provider:8081/health")

	return err
}

func (s sandboxState) startSidecar(ctx context.Context, service string, options []string, command ...string) error {
	name := s.Network + "-" + service
	args := append(s.sidecarArgs(), "--detach", "--name", name, "--network-alias", service)
	args = append(args, options...)
	args = append(args, s.Image)

	if _, err := sandboxDockerOutput(ctx, append(args, command...)...); err != nil {
		return fmt.Errorf("start agent %s sidecar: %w", service, err)
	}

	if _, err := sandboxDockerOutput(ctx, "network", "connect", s.egressNetwork(), name); err != nil {
		return fmt.Errorf("connect agent %s sidecar to egress: %w", service, err)
	}

	return nil
}

func (s sandboxState) sidecarArgs() []string {
	return []string{
		"run", "--pull=never", "--user", dockerUser(), "--read-only", "--cap-drop=all",
		"--security-opt=no-new-privileges", "--tmpfs", "/tmp:rw,noexec,nosuid,nodev,size=64m,mode=1777",
		"--label", sandboxLabel + "=" + s.Network, "--network", s.Network,
	}
}

func (s sandboxState) probe(ctx context.Context, service string, curlArgs ...string) (string, error) {
	probe, cancel := context.WithTimeout(ctx, 45*time.Second)
	defer cancel()

	args := append(s.sidecarArgs(), "--rm", "--entrypoint", "curl", s.Image,
		"--silent", "--show-error", "--retry", "4", "--retry-connrefused", "--max-time", "5")

	output, err := sandboxDockerOutput(probe, append(args, curlArgs...)...)
	if err != nil {
		return "", fmt.Errorf("check agent %s readiness: %w", service, err)
	}

	return output, nil
}

func (s sandboxState) cleanupAndForget(ctx context.Context) error {
	if err := errors.Join(
		s.cleanup(ctx),
		workerprocess.RemoveFile(filepath.Join(s.workDir, sandboxKeyFile)),
		workerprocess.RemoveFile(filepath.Join(s.workDir, sandboxMirrorACL)),
	); err != nil {
		return err
	}

	return workerprocess.RemoveFile(filepath.Join(s.workDir, sandboxStateFile))
}

func (s sandboxState) cleanup(ctx context.Context) error {
	label := "label=" + sandboxLabel + "=" + s.Network
	containerErr := removeSandboxResources(ctx, []string{"container", "ls", "--all", "--quiet", "--filter", label},
		[]string{"container", "rm", "--force"})
	networkErr := removeSandboxResources(ctx, []string{"network", "ls", "--quiet", "--filter", label},
		[]string{"network", "rm"})

	return errors.Join(containerErr, networkErr)
}

func removeSandboxResources(ctx context.Context, list, remove []string) error {
	output, err := sandboxDockerOutput(ctx, list...)
	if err != nil {
		return fmt.Errorf("list sandbox %ss: %w", list[0], err)
	}

	if ids := strings.Fields(output); len(ids) != 0 {
		_, err = sandboxDockerOutput(ctx, append(remove, ids...)...)
		if err != nil {
			return fmt.Errorf("remove sandbox %ss: %w", list[0], err)
		}
	}

	return nil
}

func sandboxDockerOutput(ctx context.Context, args ...string) (string, error) {
	output, err := dockerCommand(ctx, args...).Output()
	if err != nil {
		if exitErr, ok := errors.AsType[*exec.ExitError](err); ok {
			return "", fmt.Errorf("%w: %s", err, operation.Diagnostic(strings.TrimSpace(string(exitErr.Stderr))))
		}

		return "", err
	}

	return strings.TrimSpace(string(output)), nil
}
