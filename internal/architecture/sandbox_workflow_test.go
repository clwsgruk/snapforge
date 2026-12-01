package architecture_test

import (
	"os"
	"os/exec"
	"path/filepath"
	"strings"
	"testing"

	"go.yaml.in/yaml/v3"
)

const sandboxActionPath = "./.github/actions/setup-agent-sandbox"

type sandboxActionStep struct {
	ID   string            `yaml:"id"`
	Uses string            `yaml:"uses"`
	Env  map[string]string `yaml:"env"`
	With map[string]string `yaml:"with"`
	Run  string            `yaml:"run"`
}

type sandboxAction struct {
	Outputs map[string]struct {
		Value string `yaml:"value"`
	} `yaml:"outputs"`
	Runs struct {
		Using string              `yaml:"using"`
		Steps []sandboxActionStep `yaml:"steps"`
	} `yaml:"runs"`
}

func readSandboxAction(t *testing.T) sandboxAction {
	t.Helper()

	data, err := os.ReadFile(filepath.Join(internalRoot(t), "..", sandboxActionPath, "action.yml"))
	if err != nil {
		t.Fatalf("read sandbox action: %v", err)
	}

	var action sandboxAction
	if err := yaml.Unmarshal(data, &action); err != nil {
		t.Fatalf("decode sandbox action: %v", err)
	}

	return action
}

func TestAgentSandboxCredentialScope(t *testing.T) {
	t.Parallel()

	action := readSandboxAction(t)
	if action.Runs.Using != "composite" || len(action.Outputs) != 1 ||
		action.Outputs["image"].Value != "${{ steps.network.outputs.image }}" {
		t.Fatal("sandbox must expose only the digest-qualified image once network setup succeeds")
	}

	credentialSteps := 0

	for _, step := range action.Runs.Steps {
		for key, value := range step.Env {
			if strings.Contains(value, "registry-token") {
				credentialSteps++

				if key != "RELEASE_REGISTRY_TOKEN" || !strings.Contains(step.Run, "podman login") {
					t.Fatal("registry credential is available outside image pull")
				}
			}
		}

		if strings.Contains(step.Run, "registry-token") || strings.Contains(step.Run, "OPENROUTER") {
			t.Fatal("sandbox scripts must take the scoped registry credential from the pull step environment")
		}
	}

	if credentialSteps != 1 {
		t.Fatalf("sandbox provides the registry credential to %d steps, want 1", credentialSteps)
	}
}

func TestAgentSandboxWorkflowBindings(t *testing.T) {
	t.Parallel()

	for _, item := range []struct{ job, root string }{{"repair", "REPAIR_ROOT"}, {"classify", "CLASSIFY_ROOT"}} {
		data, err := os.ReadFile(filepath.Join(internalRoot(t), "../.github/workflows", item.job+".yml"))
		if err != nil {
			t.Fatalf("read %s workflow: %v", item.job, err)
		}

		var workflow struct {
			Jobs map[string]struct {
				Steps []sandboxActionStep `yaml:"steps"`
			} `yaml:"jobs"`
		}

		if err := yaml.Unmarshal(data, &workflow); err != nil {
			t.Fatalf("decode %s workflow: %v", item.job, err)
		}

		found := false

		for _, step := range workflow.Jobs[item.job].Steps {
			if step.ID != "sandbox" {
				continue
			}

			found = true

			if step.Uses != sandboxActionPath || step.With["digest"] != "${{ vars.SNAPFORGE_REPAIR_AGENT_DIGEST }}" ||
				step.With["registry-token"] != "${{ github.token }}" || step.With["work-root"] != "${{ env."+item.root+" }}" {
				t.Errorf("%s must use the shared setup with the trusted pin and its private root", item.job)
			}
		}

		if !found {
			t.Errorf("%s has no shared sandbox step", item.job)
		}
	}
}

const sandboxFixturePodman = `#!/bin/sh
set -eu
test -z "${RELEASE_REGISTRY_TOKEN+x}"
printf '%s\n' "$*" >> "$PODMAN_TRACE"
case "$1:$2" in
    login:--authfile)
        test "$(cat)" = "registry-fixture-token"
        printf '{}' > "$3"
        ;;
    pull:--authfile) exit 33 ;;
    network:create)
        if test "$3" = snapforge-repair-egress; then exit 34; fi
        ;;
    network:rm) exit 1 ;;
esac
`

func TestAgentSandboxSetupFailureFixtures(t *testing.T) {
	scripts := readSandboxAction(t).Runs.Steps
	if len(scripts) != 4 {
		t.Fatalf("sandbox composite has %d phases, want 4", len(scripts))
	}

	const (
		digest = "sha256:aaaaaaaaaaaaaaaaaaaaaaaaaaaaaaaaaaaaaaaaaaaaaaaaaaaaaaaaaaaaaaaa"
		image  = "ghcr.io/clwsgruk/snapforge-agent@" + digest
	)

	for _, item := range []struct {
		name       string
		index      int
		digest     string
		wantOutput string
		wantTrace  string
		wantError  bool
	}{
		{name: "missing digest", index: 0, wantError: true},
		{name: "tag is not a digest", index: 0, digest: "latest", wantError: true},
		{name: "pinned image", index: 0, digest: digest, wantOutput: "image=" + image + "\n"},
		{name: "pull failure", index: 2, wantTrace: image, wantError: true},
		{name: "partial network creation", index: 3, wantTrace: "network rm --force snapforge-repair snapforge-repair-egress", wantError: true},
	} {
		t.Run(item.name, func(t *testing.T) {
			runSandboxFixture(t, scripts[item.index].Run, item.digest, image, item.wantOutput, item.wantTrace, item.wantError)
		})
	}
}

func runSandboxFixture(t *testing.T, script, digest, image, wantOutput, wantTrace string, wantError bool) {
	t.Helper()

	root := t.TempDir()
	output := filepath.Join(root, "output")
	trace := filepath.Join(root, "trace")
	bin := t.TempDir()

	if err := os.WriteFile(filepath.Join(bin, "podman"), []byte(sandboxFixturePodman), 0o755); err != nil {
		t.Fatalf("install sandbox command fixture: %v", err)
	}

	command := exec.CommandContext(t.Context(), "bash", "-eo", "pipefail", "-c", script)
	command.Dir = filepath.Join(internalRoot(t), "..")

	command.Env = append(os.Environ(), "PATH="+bin+string(os.PathListSeparator)+os.Getenv("PATH"),
		"RELEASE_IMAGE_DIGEST="+digest, "AGENT_IMAGE="+image, "PODMAN_TRACE="+trace, "SANDBOX_ROOT="+root,
		"GITHUB_ACTOR=fixture", "GITHUB_OUTPUT="+output, "RUNNER_TEMP="+root)

	if strings.Contains(script, "podman login") {
		command.Env = append(command.Env, "RELEASE_REGISTRY_TOKEN=registry-fixture-token")
	}

	combined, err := command.CombinedOutput()
	if (err != nil) != wantError || strings.Contains(string(combined), "registry-fixture-token") {
		t.Errorf("setup output = %q, err = %v, wanted error = %t", combined, err, wantError)
	}

	checkSandboxFixtureResults(t, root, output, trace, wantOutput, wantTrace)
}

func checkSandboxFixtureResults(t *testing.T, root, output, trace, wantOutput, wantTrace string) {
	t.Helper()

	data, err := os.ReadFile(output)
	if (err != nil && !os.IsNotExist(err)) || string(data) != wantOutput {
		t.Errorf("sandbox output = %q, err = %v, want %q", data, err, wantOutput)
	}

	traceData, err := os.ReadFile(trace)
	if (err != nil && !os.IsNotExist(err)) || !strings.Contains(string(traceData), wantTrace) {
		t.Errorf("sandbox command trace = %q, err = %v, want %q", traceData, err, wantTrace)
	}

	leftovers, err := filepath.Glob(filepath.Join(root, "snapforge-agent-ghcr.*"))
	if err != nil || len(leftovers) != 0 {
		t.Errorf("registry auth file remained after sandbox setup: %v, err = %v", leftovers, err)
	}
}
