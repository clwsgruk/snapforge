package architecture_test

import (
	"maps"
	"os"
	"path/filepath"
	"strings"
	"testing"

	"go.yaml.in/yaml/v3"
)

func TestOperatorFollowupsRequireExactPublication(t *testing.T) {
	t.Parallel()

	decision := readOperatorWorkflow(t, "decision.yml")
	if got := decision.Jobs["publish"].With["producer_run_attempt"]; got != "${{ needs.decision.outputs.producer-attempt }}" {
		t.Errorf("decision publisher attempt = %q", got)
	}

	for name, command := range map[string]string{"plan-apply": "snapforge action plan-apply", "route-repair": "snapforge dispatch --kind operator-repair"} {
		job := decision.Jobs[name]
		for _, gate := range []string{
			"needs.publish.result == 'success'", "needs.decision.outputs.event-id != ''",
			"needs.publish.outputs.confirmed-event-id == needs.decision.outputs.event-id",
		} {
			if !strings.Contains(job.If, gate) {
				t.Errorf("%s lacks publication gate %q", name, gate)
			}
		}

		if !operatorWorkflowInvokes(decision, name, command) {
			t.Errorf("%s does not invoke %s", name, command)
		}
	}

	if !maps.Equal(decision.Jobs["plan-apply"].Permissions, map[string]string{"contents": "read"}) ||
		!maps.Equal(decision.Jobs["route-repair"].Permissions, map[string]string{"contents": "read", "actions": "write"}) {
		t.Error("operator follow-up permissions lost least-privilege scope")
	}
}

func TestOperatorTargetCredentialStaysInApply(t *testing.T) {
	t.Parallel()

	workflow := readOperatorWorkflow(t, "apply.yml")

	apply := workflow.Jobs["apply"]
	if apply.Environment != "target-writes" {
		t.Errorf("apply environment = %q", apply.Environment)
	}

	if !operatorWorkflowInvokes(workflow, "apply", "snapforge action prepare --kind apply") {
		t.Error("apply does not use typed action request preparation")
	}

	for _, step := range apply.Steps {
		if _, ok := step.Env["SNAPFORGE_TARGET_PAT"]; ok && !strings.Contains(step.Run, "snapforge action apply") {
			t.Error("target credential is available outside the apply phase")
		}
	}

	if got := workflow.Jobs["publish"].With["producer_run_attempt"]; got != "${{ needs.apply.outputs.producer-attempt }}" {
		t.Errorf("apply publisher attempt = %q", got)
	}
}

func operatorWorkflowInvokes(workflow automaticWorkflow, job, command string) bool {
	for _, step := range workflow.Jobs[job].Steps {
		if strings.Contains(step.Run, command) {
			return true
		}
	}

	return false
}

func readOperatorWorkflow(t *testing.T, filename string) automaticWorkflow {
	t.Helper()

	data, err := os.ReadFile(filepath.Join(filepath.Dir(internalRoot(t)), ".github", "workflows", filename))
	if err != nil {
		t.Fatalf("read %s: %v", filename, err)
	}

	var workflow automaticWorkflow
	if err := yaml.Unmarshal(data, &workflow); err != nil {
		t.Fatalf("decode %s: %v", filename, err)
	}

	return workflow
}

func TestHistoricalOperatorWorkflowsCanPrepareRequests(t *testing.T) {
	t.Parallel()

	path := filepath.Join(filepath.Dir(internalRoot(t)), ".github", "actions", "prepare-action-request", "action.yml")

	data, err := os.ReadFile(path)
	if err != nil {
		t.Fatalf("read historical operator request action: %v", err)
	}

	for _, contract := range []string{"using: composite", "snapforge-action-request-v1", "action-request.json"} {
		if !strings.Contains(string(data), contract) {
			t.Errorf("historical operator request action lacks %q", contract)
		}
	}
}
