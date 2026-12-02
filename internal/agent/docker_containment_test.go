package agent

import (
	"context"
	"fmt"
	"net"
	"net/http"
	"net/http/httptest"
	"os"
	"os/exec"
	"path/filepath"
	"strconv"
	"strings"
	"testing"
	"time"
)

// TestOpenCodeDockerBoundary trials the hosted Docker daemon with synthetic
// credentials and the same filesystem policy used by the production agent.
func TestOpenCodeDockerBoundary(t *testing.T) {
	image := os.Getenv("SNAPFORGE_DOCKER_TRIAL_IMAGE")
	if image == "" {
		t.Skip("requires the hosted Docker trial")
	}

	worker, err := filepath.Abs(os.Getenv("SNAPFORGE_DOCKER_TRIAL_WORKER"))
	if err != nil || os.Getenv("SNAPFORGE_DOCKER_TRIAL_WORKER") == "" || os.Getuid() == 0 {
		t.Fatal("the trial requires a built worker and a non-root runner user")
	}

	d := dockerTrial{t: t, config: t.TempDir(), identity: fmt.Sprintf("%d:%d", os.Getuid(), os.Getgid())}
	name := "snapforge-trial-" + strconv.Itoa(os.Getpid())
	classifyNet, repairNet, egressNet := name+"-classify", name+"-repair", name+"-egress"
	d.network(classifyNet, "--internal", "--opt", "com.docker.network.bridge.gateway_mode_ipv4=isolated")
	d.network(repairNet, "--internal", "--opt", "com.docker.network.bridge.gateway_mode_ipv4=isolated")
	d.network(egressNet)
	d.startServices(image, worker, name, classifyNet, repairNet, egressNet)

	hostURL := d.hostCanary()

	mirrorIPs, err := net.DefaultResolver.LookupNetIP(t.Context(), "ip4", "proxy.golang.org")
	if err != nil || len(mirrorIPs) == 0 {
		t.Fatalf("resolve public mirror for direct egress check: %v", err)
	}

	t.Setenv("GITHUB_TOKEN", "github-token-fixture")
	t.Setenv("ACTIONS_RUNTIME_TOKEN", "actions-token-fixture")
	t.Setenv("OPENROUTER_API_KEY", "openrouter-key-fixture")

	for _, scenario := range []struct {
		purpose Purpose
		network string
	}{{Classify, classifyNet}, {Remediate, repairNet}} {
		t.Run(string(scenario.purpose), func(t *testing.T) {
			probe := d
			probe.t = t
			probe.checkAgent(image, scenario.network, hostURL, mirrorIPs[0].String(), scenario.purpose)
		})
	}
}

type dockerTrial struct {
	t        *testing.T
	config   string
	identity string
}

func (d dockerTrial) run(args ...string) string {
	d.t.Helper()

	ctx, cancel := context.WithTimeout(context.WithoutCancel(d.t.Context()), time.Minute)
	defer cancel()

	command := exec.CommandContext(ctx, "docker", append([]string{"--config", d.config, "--host", "unix:///var/run/docker.sock"}, args...)...)
	command.Env = podmanEnvironment()

	output, err := command.CombinedOutput()
	if err != nil {
		d.t.Fatalf("docker %s: %v\n%s", args[0], err, output)
	}

	return strings.TrimSpace(string(output))
}

func (d dockerTrial) network(name string, options ...string) {
	d.run(append(append([]string{"network", "create"}, options...), name)...)
	d.t.Cleanup(func() { d.run("network", "rm", name) })
}

func (d dockerTrial) startServices(image, worker, name, classifyNet, repairNet, egressNet string) {
	root := d.t.TempDir()
	key, config := filepath.Join(root, "provider"), filepath.Join(root, "mirrors.conf")
	mirrors := `http_port 3128
acl allowed dstdomain proxy.golang.org
acl tls port 443
http_access allow CONNECT allowed tls
http_access deny all
cache deny all
access_log none
cache_log /dev/stderr
pid_filename none
coredump_dir /tmp
`

	if err := os.WriteFile(key, []byte("provider-fixture"), 0o600); err != nil {
		d.t.Fatal(err)
	}

	if err := os.WriteFile(config, []byte(mirrors), 0o600); err != nil {
		d.t.Fatal(err)
	}

	d.sidecar(image, name+"-gateway", "provider", classifyNet, egressNet, []string{
		"--volume", key + ":/run/provider-key:ro", "--volume", worker + ":/usr/local/bin/snapforge:ro",
		"--entrypoint", "/usr/local/bin/snapforge",
	}, "serve-gateway", "--listen=0.0.0.0:8081", "--credential=/run/provider-key")
	d.run("network", "connect", "--alias", "provider", repairNet, name+"-gateway")

	if err := os.Remove(key); err != nil {
		d.t.Fatal(err)
	}

	d.sidecar(image, name+"-mirrors", "mirrors", repairNet, egressNet, []string{
		"--volume", config + ":/etc/squid/trial.conf:ro", "--entrypoint", "/usr/sbin/squid",
	}, "-N", "-f", "/etc/squid/trial.conf")
}

func (d dockerTrial) sidecar(image, name, alias, internalNet, egressNet string, options []string, command ...string) {
	args := []string{
		"run", "--detach", "--name", name, "--pull=never", "--user", d.identity,
		"--read-only", "--cap-drop=all", "--security-opt=no-new-privileges",
		"--tmpfs", "/tmp:rw,nosuid,nodev", "--network", internalNet, "--network-alias", alias,
	}
	args = append(args, options...)
	args = append(args, image)

	d.t.Cleanup(func() { d.run("rm", "--force", name) })
	d.run(append(args, command...)...)
	d.run("network", "connect", egressNet, name)
}

func (d dockerTrial) hostCanary() string {
	d.t.Helper()
	ip := d.run("network", "inspect", "bridge", "--format", "{{(index .IPAM.Config 0).Gateway}}")

	listener, err := net.Listen("tcp4", net.JoinHostPort(ip, "0"))
	if err != nil {
		d.t.Fatalf("start host-only probe: %v", err)
	}

	server := httptest.NewUnstartedServer(http.HandlerFunc(func(w http.ResponseWriter, _ *http.Request) {
		w.WriteHeader(http.StatusNoContent)
	}))
	if err := server.Listener.Close(); err != nil {
		d.t.Fatal(err)
	}

	server.Listener = listener
	server.Start()
	d.t.Cleanup(server.Close)

	return server.URL
}

func (d dockerTrial) checkAgent(image, network, hostURL, mirrorIP string, purpose Purpose) {
	d.t.Helper()
	input := boundaryRunInput(d.t)

	runnerFile := filepath.Join(d.t.TempDir(), "runner-only")
	if err := os.WriteFile(runnerFile, []byte("fixture"), 0o600); err != nil {
		d.t.Fatal(err)
	}

	input.Profile.Name = "opencode"
	input.Profile.Network = network
	input.Profile.Image = image
	input.Profile.Command = []string{"bash", "-ec", dockerBoundaryProbe, "trial", runnerFile, string(purpose), hostURL, mirrorIP}

	args, err := containerArgumentsWithIdentity(input.Profile, purpose, input.Workspace, input.OutputDirectory, input.OutputDirectory,
		network+"-"+string(purpose), "--user", d.identity)
	if err != nil {
		d.t.Fatal(err)
	}

	d.run(args...)

	if _, err := os.Stat(filepath.Join(input.OutputDirectory, "canary")); err != nil {
		d.t.Fatalf("inspect the agent's output: %v", err)
	}
}

const dockerBoundaryProbe = `
test -z "${GITHUB_TOKEN:-}${ACTIONS_RUNTIME_TOKEN:-}${OPENROUTER_API_KEY:-}"
test ! -e "$1"
test ! -e /run/provider-key
test ! -S /var/run/docker.sock
test ! -S /run/podman/podman.sock
test ! -w /workspace/.git/config
test "$(id -u)" -ne 0
touch /output/canary
curl --fail --silent --show-error --noproxy '*' --retry 6 --retry-connrefused --max-time 5 http://provider:8081/health
if [ "$2" = classify ]; then
    test ! -w /workspace
    if getent hosts mirrors; then
        echo 'The mirror proxy was reachable from classification'
        exit 1
    fi
    OPENCODE_DISABLE_MODELS_FETCH=1 OPENCODE_CONFIG=/etc/opencode/opencode.json \
        SNAPFORGE_OPENROUTER_URL=http://provider:8081/api/v1 \
        opencode --standalone --log-level warn models > /tmp/models
    grep -Fxq 'openrouter/openai/gpt-6.1-sol' /tmp/models
else
    touch /workspace/canary
    curl --fail --silent --show-error --noproxy '' --proxy http://mirrors:3128 --retry 3 --max-time 10 --head https://proxy.golang.org/ --output /dev/null
    test "$(curl --silent --show-error --noproxy '' --proxy http://mirrors:3128 --max-time 5 --output /dev/null --write-out '%{http_connect}' https://openrouter.ai/ 2>/dev/null || true)" = 403
fi
if getent ahostsv4 proxy.golang.org; then
    echo 'External DNS was reachable'
    exit 1
fi
if curl --silent --insecure --noproxy '*' --max-time 4 --resolve "proxy.golang.org:443:$4" https://proxy.golang.org/ --output /dev/null; then
    echo 'Direct public egress was reachable'
    exit 1
fi
if curl --silent --noproxy '*' --max-time 4 "$3" --output /dev/null; then
    echo 'The host-only listener was reachable'
    exit 1
fi
`
