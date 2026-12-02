package agent

import (
	"context"
	"net"
	"net/http"
	"net/http/httptest"
	"os"
	"path/filepath"
	"strings"
	"testing"
	"time"
)

// TestOpenCodeDockerBoundary checks the production sandbox and agent container
// before hosted workflows switch to Docker.
func TestOpenCodeDockerBoundary(t *testing.T) {
	image := os.Getenv("SNAPFORGE_DOCKER_TRIAL_IMAGE")
	if image == "" {
		t.Skip("requires the hosted Docker fixture")
	}

	worker, err := filepath.Abs(os.Getenv("SNAPFORGE_DOCKER_TRIAL_WORKER"))
	if err != nil || os.Getenv("SNAPFORGE_DOCKER_TRIAL_WORKER") == "" {
		t.Fatal("the hosted fixture requires a built worker")
	}

	if err := (Docker{}).Preflight(t.Context()); err != nil {
		t.Fatalf("check the hosted Docker runner: %v", err)
	}

	hostURL := dockerHostCanary(t)

	mirrorIPs, err := net.DefaultResolver.LookupNetIP(t.Context(), "ip4", "proxy.golang.org")
	if err != nil || len(mirrorIPs) == 0 {
		t.Fatalf("resolve public mirror for direct egress check: %v", err)
	}

	t.Setenv("GITHUB_TOKEN", "github-token-fixture")
	t.Setenv("ACTIONS_RUNTIME_TOKEN", "actions-token-fixture")
	t.Setenv("OPENROUTER_API_KEY", "openrouter-key-fixture")

	for _, purpose := range []Purpose{Classify, Remediate} {
		t.Run(string(purpose), func(t *testing.T) {
			sandbox := prepareDockerBoundarySandbox(t, worker, image, purpose)
			checkDockerAgent(t, sandbox, hostURL, mirrorIPs[0].String())
		})
	}
}

func prepareDockerBoundarySandbox(t *testing.T, worker, image string, purpose Purpose) sandboxState {
	t.Helper()

	directory := filepath.Join(t.TempDir(), "sandbox")
	if err := os.Mkdir(directory, 0o700); err != nil {
		t.Fatalf("create sandbox directory: %v", err)
	}

	sandbox, err := newSandbox(directory, purpose, image)
	if err != nil {
		t.Fatalf("construct sandbox: %v", err)
	}

	t.Cleanup(func() {
		ctx, cancel := context.WithTimeout(context.WithoutCancel(t.Context()), time.Minute)
		defer cancel()

		if err := sandbox.cleanup(ctx); err != nil {
			t.Errorf("clean up hosted sandbox: %v", err)
		}
	})

	if err := sandbox.prepare(t.Context()); err != nil {
		t.Fatalf("prepare hosted sandbox: %v", err)
	}

	if err := sandbox.startProvider(t.Context(), worker, "provider-fixture"); err != nil {
		t.Fatalf("start fixture provider: %v", err)
	}

	return sandbox
}

func dockerHostCanary(t *testing.T) string {
	t.Helper()

	output, err := dockerCommand(t.Context(), "network", "inspect", "bridge", "--format", "{{(index .IPAM.Config 0).Gateway}}").Output()
	if err != nil {
		t.Fatalf("inspect host bridge: %v", err)
	}

	ip := strings.TrimSpace(string(output))

	listener, err := net.Listen("tcp4", net.JoinHostPort(ip, "0"))
	if err != nil {
		t.Fatalf("start host-only probe: %v", err)
	}

	server := httptest.NewUnstartedServer(http.HandlerFunc(func(w http.ResponseWriter, _ *http.Request) {
		w.WriteHeader(http.StatusNoContent)
	}))
	if err := server.Listener.Close(); err != nil {
		t.Fatalf("close the fixture's default listener: %v", err)
	}

	server.Listener = listener
	server.Start()
	t.Cleanup(server.Close)

	return server.URL
}

func checkDockerAgent(t *testing.T, sandbox sandboxState, hostURL, mirrorIP string) {
	t.Helper()

	input := boundaryRunInput(t)

	runnerFile := filepath.Join(t.TempDir(), "runner-only")
	if err := os.WriteFile(runnerFile, []byte("fixture"), 0o600); err != nil {
		t.Fatalf("create private runner canary: %v", err)
	}

	input.Task.Purpose = sandbox.Purpose
	input.Profile.Name = "opencode"
	input.Profile.Network = sandbox.Network
	input.Profile.Image = sandbox.Image
	input.Profile.Command = []string{"bash", "-ec", dockerBoundaryProbe, "trial", runnerFile, string(sandbox.Purpose), hostURL, mirrorIP}

	output, provider, err := prepareAttemptOutput(input.OutputDirectory, input.Task)
	if err != nil {
		t.Fatalf("prepare hosted attempt output: %v", err)
	}

	if err := verifyDockerNetwork(t.Context(), sandbox.Network); err != nil {
		t.Fatalf("verify sandbox network: %v", err)
	}

	ctx, cancel := context.WithTimeout(t.Context(), input.Profile.Timeout)
	defer cancel()

	if err := runAgentContainer(ctx, input, input.Workspace, output, provider); err != nil {
		log, readErr := os.ReadFile(filepath.Join(output, "execution.log"))
		t.Fatalf("run agent container: %v; read log: %v: %s", err, readErr, log)
	}

	if _, err := os.Stat(filepath.Join(provider, "canary")); err != nil {
		t.Fatalf("inspect the agent's output: %v", err)
	}

	log, err := os.ReadFile(filepath.Join(output, "execution.log"))
	if err != nil || !strings.Contains(string(log), "hosted agent output") {
		t.Fatalf("check attached agent output: %v: %s", err, log)
	}
}

const dockerBoundaryProbe = `
test -z "${GITHUB_TOKEN:-}${ACTIONS_RUNTIME_TOKEN:-}${OPENROUTER_API_KEY:-}"
test ! -e "$1"
test ! -e /run/provider-key
test ! -S /var/run/docker.sock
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
echo 'hosted agent output'
`
