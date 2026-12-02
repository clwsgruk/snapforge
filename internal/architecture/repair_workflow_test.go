package architecture_test

import (
	"os"
	"os/exec"
	"path/filepath"
	"regexp"
	"slices"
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
		Needs       any               `yaml:"needs"`
		If          string            `yaml:"if"`
		With        map[string]any    `yaml:"with"`
		Outputs     map[string]string `yaml:"outputs"`
		Steps       []struct {
			ID   string         `yaml:"id"`
			Name string         `yaml:"name"`
			If   string         `yaml:"if"`
			Uses string         `yaml:"uses"`
			Run  string         `yaml:"run"`
			Env  map[string]any `yaml:"env"`
			With map[string]any `yaml:"with"`
		} `yaml:"steps"`
	} `yaml:"jobs"`
}

func readRepairWorkflow(t *testing.T) (repairWorkflow, []byte) {
	t.Helper()

	path := filepath.Join(filepath.Dir(internalRoot(t)), ".github", "workflows", "repair.yml")

	data, err := os.ReadFile(path)
	if err != nil {
		t.Fatalf("read repair workflow: %v", err)
	}

	var workflow repairWorkflow
	if err := yaml.Unmarshal(data, &workflow); err != nil {
		t.Fatalf("parse repair workflow: %v", err)
	}

	return workflow, data
}

func TestRepairWorkflowSecurityAndHandoffContract(t *testing.T) {
	t.Parallel()

	workflow, data := readRepairWorkflow(t)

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

	stage := workflow.Jobs["stage"]

	dependencies, _ := stage.Needs.([]any)
	if stage.Environment != "target-writes" || !slices.Equal(dependencies, []any{"repair", "publish"}) ||
		!strings.Contains(stage.If, "needs.publish.result == 'success'") ||
		!strings.Contains(stage.If, "needs.repair.outputs.validated == 'true'") ||
		!strings.Contains(stage.If, "needs.publish.outputs.confirmed-event-id == needs.repair.outputs.event-id") ||
		workflow.Jobs["publish"].With["producer_run_attempt"] != "${{ needs.repair.outputs.run-attempt }}" ||
		workflow.Jobs["publish"].With["producer_event_id"] != "${{ needs.repair.outputs.event-id }}" {
		t.Error("staging must follow exact validation publication in the isolated target environment")
	}

	targetSteps := 0
	stageUploaded, stageFailure := false, false

	for _, step := range stage.Steps {
		if step.Name == "Upload the bound stage result" {
			stageUploaded = true
		}

		if step.Name == "Mark the staging job failed for rerun" {
			stageFailure = stageUploaded && strings.Contains(step.If, "'worker-error'") && step.Run == "exit 1"
		}

		for name, value := range step.Env {
			if strings.Contains(name, "OPENROUTER") {
				t.Error("staging receives the provider credential")
			}

			if name == "GH_TOKEN" && value == "${{ secrets.SNAPFORGE_TARGET_PAT }}" {
				targetSteps++
			}
		}
	}

	publishStage := workflow.Jobs["publish-staging"]
	if targetSteps != 1 || !stageFailure || !strings.Contains(publishStage.If, "always()") ||
		publishStage.With["producer_run_attempt"] != "${{ needs.stage.outputs.run-attempt }}" ||
		publishStage.With["producer_event_id"] != "${{ needs.stage.outputs.event-id }}" {
		t.Error("staging must isolate target credentials and confirm the stage result")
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

				if value != "${{ secrets.OPENROUTER_API_KEY }}" || step.ID != "provider" ||
					!strings.Contains(step.Run, "snapforge agent start-provider") {
					t.Errorf("unexpected provider secret source in %s: %v", step.Name, value)
				}
			}

			if name == "SNAPFORGE_ADMISSION_TOKEN" && step.Name != "Admit the published repair and retrieve its predecessor" {
				t.Errorf("step %s exposes the admission token outside the trusted read step", step.Name)
			}

			if name == "SNAPFORGE_REGISTRY_TOKEN" && (step.ID != "sandbox" || value != "${{ github.token }}") {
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

func TestRepairWorkflowUsesWorkerPhases(t *testing.T) {
	t.Parallel()

	workflow, data := readRepairWorkflow(t)
	if strings.Contains(string(data), "jq ") {
		t.Error("repair workflow must hand request encoding and envelope manipulation to the worker")
	}

	repair := workflow.Jobs["repair"]
	if repair.Outputs["candidate-artifact"] != "${{ steps.finalize.outputs.candidate-artifact }}" ||
		repair.Outputs["run-attempt"] != "${{ steps.finalize.outputs.run-attempt }}" ||
		workflow.Jobs["stage"].Outputs["run-attempt"] != "${{ steps.stage.outputs.run-attempt }}" {
		t.Error("downstream jobs need finalized artifact metadata and the attempt that emitted each envelope")
	}

	phases := []string{
		"date --utc",
		"snapforge repair prepare",
		"snapforge repair admit",
		"Prepare the pinned agent sandbox",
		"Set up LXD",
		"Prepare the isolated native validator template",
		"snapforge agent start-provider",
		"snapforge repair run",
		"snapforge repair normalize",
		"Upload redacted attempt statistics",
		"Upload the validated candidate",
		"snapforge repair finalize",
		"Upload the operation envelope",
	}
	next := 0

	for _, step := range repair.Steps {
		if next < len(phases) && (step.Name == phases[next] || strings.Contains(step.Run, phases[next])) {
			next++
		}

		if step.ID == "work" && step.If != "steps.provider.outcome == 'success'" {
			t.Error("repair may run without a verified provider gateway")
		}

		if step.ID == "normalize" && step.Env["STEP_OUTCOME"] != "${{ steps.work.outcome == 'skipped' && steps.provider.outcome || steps.work.outcome }}" {
			t.Error("repair normalization must receive the provider outcome when the worker is skipped")
		}
	}

	if next < len(phases) {
		t.Errorf("repair workflow omits or misorders phase %q", phases[next])
	}
}
