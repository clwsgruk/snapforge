package architecture_test

import (
	"os"
	"path/filepath"
	"strings"
	"testing"

	"go.yaml.in/yaml/v3"
)

func TestAgentSandboxWorkflowBindings(t *testing.T) {
	t.Parallel()

	for job, purpose := range map[string]string{"classify": "classify", "repair": "remediate"} {
		t.Run(job, func(t *testing.T) {
			checkAgentSandboxWorkflow(t, job, purpose)
		})
	}
}

func checkAgentSandboxWorkflow(t *testing.T, job, purpose string) {
	t.Helper()

	data, err := os.ReadFile(filepath.Join(internalRoot(t), "../.github/workflows", job+".yml"))
	if err != nil {
		t.Fatalf("read %s workflow: %v", job, err)
	}

	var workflow struct {
		Jobs map[string]struct {
			Steps []struct {
				ID  string            `yaml:"id"`
				Env map[string]string `yaml:"env"`
				Run string            `yaml:"run"`
			} `yaml:"steps"`
		} `yaml:"jobs"`
	}

	if err := yaml.Unmarshal(data, &workflow); err != nil {
		t.Fatalf("decode %s workflow: %v", job, err)
	}

	credentialSteps := 0

	for _, step := range workflow.Jobs[job].Steps {
		token, exists := step.Env["SNAPFORGE_REGISTRY_TOKEN"]
		if !exists {
			continue
		}

		credentialSteps++

		if step.ID != "sandbox" || !strings.HasPrefix(step.Run, "snapforge agent prepare ") ||
			!strings.Contains(step.Run, "--purpose "+purpose+" ") ||
			step.Env["AGENT_IMAGE_DIGEST"] != "${{ vars.SNAPFORGE_REPAIR_AGENT_DIGEST }}" || token != "${{ github.token }}" {
			t.Error("the registry credential must be scoped to preparing the pinned agent sandbox")
		}
	}

	if credentialSteps != 1 {
		t.Errorf("registry credential is available to %d steps, want 1", credentialSteps)
	}
}
