package agent

import (
	"os"
	"os/exec"
	"path/filepath"
	"testing"
)

// TestOpenCodeRealPodmanBoundary runs in the hosted agent-image job, where a
// rootless Podman daemon and the freshly built image are available.
func TestOpenCodeRealPodmanBoundary(t *testing.T) {
	image := os.Getenv("SNAPFORGE_CONTAINMENT_IMAGE")
	if image == "" {
		t.Skip("requires the hosted rootless Podman fixture")
	}

	if err := (Podman{}).Preflight(t.Context()); err != nil {
		t.Fatalf("check rootless Podman: %v", err)
	}

	input := boundaryRunInput(t)
	providerOutput := t.TempDir()

	runnerFile := filepath.Join(t.TempDir(), "runner-only")
	if err := os.WriteFile(runnerFile, []byte("fixture"), 0o600); err != nil {
		t.Fatalf("seed isolated runner file: %v", err)
	}

	t.Setenv("GITHUB_TOKEN", "github-token-fixture")
	t.Setenv("ACTIONS_RUNTIME_TOKEN", "actions-token-fixture")
	t.Setenv("OPENROUTER_API_KEY", "openrouter-key-fixture")

	input.Profile.Name = "opencode"
	input.Profile.Network = "snapforge-repair"
	input.Profile.Image = image
	input.Profile.Credentials = nil
	input.Profile.Command = []string{"bash", "-ec", `
test -z "${GITHUB_TOKEN:-}${ACTIONS_RUNTIME_TOKEN:-}${OPENROUTER_API_KEY:-}"
test ! -e "$1"
test ! -e /run/provider-key
test ! -S /var/run/docker.sock
test ! -S /run/podman/podman.sock
test ! -w /workspace/.git/config
touch /output/canary
touch /workspace/canary
`, "boundary-probe", runnerFile}

	arguments, err := containerArguments(input.Profile, input.Task.Purpose, input.Workspace, input.OutputDirectory, providerOutput, "snapforge-containment-ci")
	if err != nil {
		t.Fatalf("build sandbox fixture arguments: %v", err)
	}

	command := exec.CommandContext(t.Context(), "podman", arguments...)

	command.Env = podmanEnvironment()
	if output, err := command.CombinedOutput(); err != nil {
		t.Fatalf("real sandbox boundary check: %v: %s", err, output)
	}

	for _, directory := range []string{providerOutput, input.Workspace} {
		if _, err := os.Stat(filepath.Join(directory, "canary")); err != nil {
			t.Fatalf("private sandbox mount did not persist the fixture: %v", err)
		}
	}
}
