package architecture_test

import (
	"os"
	"os/exec"
	"path/filepath"
	"regexp"
	"strings"
	"testing"

	"go.yaml.in/yaml/v3"
)

type repairWorkflow struct {
	RunName     string            `yaml:"run-name"`
	Permissions map[string]string `yaml:"permissions"`
	Jobs        map[string]struct {
		RunsOn      string            `yaml:"runs-on"`
		Timeout     int               `yaml:"timeout-minutes"`
		Environment string            `yaml:"environment"`
		Permissions map[string]string `yaml:"permissions"`
		Uses        string            `yaml:"uses"`
		Secrets     string            `yaml:"secrets"`
		Steps       []struct {
			Name string         `yaml:"name"`
			If   string         `yaml:"if"`
			Uses string         `yaml:"uses"`
			Run  string         `yaml:"run"`
			Env  map[string]any `yaml:"env"`
			With map[string]any `yaml:"with"`
		} `yaml:"steps"`
	} `yaml:"jobs"`
}

func TestRepairWorkflowSecurityAndHandoffContract(t *testing.T) {
	t.Parallel()
	path := filepath.Join(filepath.Dir(internalRoot(t)), ".github", "workflows", "repair.yml")

	data, err := os.ReadFile(path)
	if err != nil {
		t.Fatalf("read repair workflow: %v", err)
	}

	var workflow repairWorkflow
	if err := yaml.Unmarshal(data, &workflow); err != nil {
		t.Fatalf("parse repair workflow: %v", err)
	}

	if len(workflow.Permissions) != 0 || strings.Contains(string(data), "id-token") {
		t.Error("repair workflow grants ambient or OIDC permissions")
	}

	repair := workflow.Jobs["repair"]
	if repair.RunsOn != hostedRunner || repair.Timeout != 330 || repair.Environment != "repair-agent" ||
		len(repair.Permissions) != 3 || repair.Permissions["contents"] != "read" || repair.Permissions["actions"] != "read" || repair.Permissions["packages"] != "read" {
		t.Errorf("repair job security settings = %#v", repair)
	}

	if workflow.Jobs["publish"].Uses != "./.github/workflows/publish-state.yml" || workflow.Jobs["publish"].Secrets != "inherit" {
		t.Error("repair does not expose the publisher environment secret to the reusable effect path")
	}

	if _, exists := workflow.Jobs["stage"]; exists {
		t.Error("packet F must not stage; trusted staging belongs to packet E")
	}

	secretSteps := 0
	lxdPinned := false
	candidateUploadGuarded := false
	publicationGuarded := false

	for _, step := range repair.Steps {
		if strings.Contains(step.Run, "secrets.OPENROUTER_API_KEY") {
			secretSteps++
		}

		if step.Run != "" {
			script := filepath.Join(t.TempDir(), "step.sh")
			if err := os.WriteFile(script, []byte(step.Run), 0o600); err != nil {
				t.Fatalf("write step script: %v", err)
			}

			if output, err := exec.CommandContext(t.Context(), "bash", "-n", script).CombinedOutput(); err != nil {
				t.Errorf("step %s has invalid Bash: %v: %s", step.Name, err, output)
			}
		}

		if strings.HasPrefix(step.Uses, "canonical/setup-lxd@") {
			lxdPinned = regexp.MustCompile(`^canonical/setup-lxd@[0-9a-f]{40}$`).MatchString(step.Uses)
		}

		if step.Name == "Upload the validated candidate" {
			path, ok := step.With["path"].(string)
			candidateUploadGuarded = ok && strings.Contains(step.If, "validated") && step.With["retention-days"] == 60 &&
				!strings.Contains(path, "transcript")
		}

		if step.Name == "Upload the operation envelope" {
			publicationGuarded = strings.Contains(step.If, "steps.finalize.outcome == 'success'") &&
				step.With["name"] == "snapforge-envelope-${{ steps.finalize.outputs.event-id }}"
		}

		for name, value := range step.Env {
			if name == "OPENROUTER_API_KEY" || name == "GITHUB_TOKEN" || name == "ACTIONS_RUNTIME_TOKEN" {
				t.Errorf("step %s exposes credential %s as an environment variable", step.Name, name)
			}

			if name == "SNAPFORGE_OPENROUTER_SECRET" {
				secretSteps++

				if value != "${{ secrets.OPENROUTER_API_KEY }}" {
					t.Errorf("unexpected provider secret source in %s: %v", step.Name, value)
				}
			}

			if name == "SNAPFORGE_ADMISSION_TOKEN" && step.Name != "Admit the published repair and retrieve its predecessor" {
				t.Errorf("step %s exposes the admission token outside the trusted read step", step.Name)
			}

			if name == "RELEASE_REGISTRY_TOKEN" && step.Name != "Pull the pinned release image" {
				t.Errorf("step %s exposes the registry token outside the trusted pull step", step.Name)
			}
		}
	}

	if secretSteps != 1 || !lxdPinned || !candidateUploadGuarded || !publicationGuarded {
		t.Errorf("repair credential/LXD/candidate contract failed: secret_steps=%d lxd=%t candidate=%t publication=%t", secretSteps, lxdPinned, candidateUploadGuarded, publicationGuarded)
	}

	prefix := "snapforge:repair:op=${{ inputs.operation_id }};repo=${{ inputs.repository }};finding=${{ inputs.finding_id }};"
	if !strings.HasPrefix(workflow.RunName, prefix) ||
		!strings.HasSuffix(workflow.RunName, ";parent=${{ inputs.parent_operation_id }};retry=${{ inputs.retry_of }};iteration=${{ inputs.iteration }};request=${{ inputs.request_id }}") {
		t.Errorf("repair run-name does not use the data-branch grammar: %s", workflow.RunName)
	}
}
