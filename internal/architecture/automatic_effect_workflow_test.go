package architecture_test

import (
	"maps"
	"os"
	"path/filepath"
	"strings"
	"testing"

	"go.yaml.in/yaml/v3"
)

type automaticWorkflow struct {
	On   map[string]any `yaml:"on"`
	Jobs map[string]struct {
		If          string            `yaml:"if"`
		Environment string            `yaml:"environment"`
		Permissions map[string]string `yaml:"permissions"`
		With        map[string]string `yaml:"with"`
		Outputs     map[string]string `yaml:"outputs"`
		Steps       []struct {
			ID  string            `yaml:"id"`
			If  string            `yaml:"if"`
			Env map[string]string `yaml:"env"`
			Run string            `yaml:"run"`
		} `yaml:"steps"`
	} `yaml:"jobs"`
}

func TestAutomaticEffectsCredentialIsolation(t *testing.T) {
	t.Parallel()

	load := func(filename string) automaticWorkflow {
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

	automatic := load("auto-apply.yml")
	if _, dispatch := automatic.On["workflow_dispatch"]; !dispatch || len(automatic.On) != 1 {
		t.Errorf("automatic workflow triggers = %v, want only workflow_dispatch", automatic.On)
	}

	admission, consumer := automatic.Jobs["admission"], automatic.Jobs["apply"]
	for _, condition := range []string{
		"github.repository == 'clwsgruk/snapforge'", "github.ref == 'refs/heads/gha'",
		"github.actor == 'github-actions[bot]'", "github.triggering_actor == 'github-actions[bot]'", "github.event.sender.id == 41898282",
	} {
		if !strings.Contains(admission.If, condition) || !strings.Contains(consumer.If, condition) {
			t.Errorf("automatic effect admission or execution gate lacks %q", condition)
		}
	}

	publisher := automatic.Jobs["publish-admission"]

	if !strings.Contains(publisher.With["producer_event_id"], "needs.admission.outputs.event-id") ||
		!strings.Contains(consumer.If, "needs.publish-admission.result == 'success'") ||
		!strings.Contains(consumer.If, "needs.publish-admission.outputs.confirmed-event-id == needs.admission.outputs.event-id") ||
		!strings.Contains(consumer.If, "needs.admission.outputs.event-id != ''") {
		t.Error("automatic write job must require confirmation of the admission event")
	}

	if !strings.Contains(publisher.With["producer_run_attempt"], "needs.admission.outputs.run-attempt") ||
		!strings.Contains(automatic.Jobs["publish-outcome"].With["producer_run_attempt"], "needs.apply.outputs.run-attempt") ||
		!strings.Contains(admission.Outputs["run-attempt"], "steps.worker.outputs.run-attempt") ||
		!strings.Contains(consumer.Outputs["run-attempt"], "steps.apply.outputs.run-attempt || steps.reconcile.outputs.run-attempt") {
		t.Error("publisher attempt must follow the job that produced the event")
	}

	var (
		credentialSteps int
		foundAdmission  bool
	)

	for name, job := range automatic.Jobs {
		if (name == "apply" && job.Environment != "target-writes") || (name != "apply" && job.Environment != "") ||
			!maps.Equal(job.Permissions, map[string]string{"contents": "read"}) {
			t.Errorf("unexpected environment or permissions on automatic job %s", name)
		}

		for _, step := range job.Steps {
			if name == "admission" && strings.Contains(step.Run, "snapforge action admit-automatic") {
				foundAdmission = true
			}

			if _, ok := step.Env["SNAPFORGE_TARGET_PAT"]; !ok {
				continue
			}

			credentialSteps++

			if name != "apply" || !validAutomaticCredentialStep(step.ID, step.If, step.Run) {
				t.Error("target credential is available outside the gated execution step")
			}
		}
	}

	if credentialSteps != 2 {
		t.Errorf("automatic workflow has %d target credential steps, want two mutually exclusive phases", credentialSteps)
	}

	if !foundAdmission {
		t.Error("automatic admission job must invoke snapforge action admit-automatic")
	}

	monitor := load("monitor.yml")

	route := monitor.Jobs["route-auto-effects"]
	if route.Environment != "" || !maps.Equal(route.Permissions, map[string]string{"contents": "read", "actions": "write"}) ||
		!strings.Contains(route.If, "needs.publish.result == 'success'") ||
		!strings.Contains(route.If, "needs.reconcile.outputs.event-id != ''") {
		t.Error("unexpected privilege or missing scan confirmation on automatic routing job")
	}

	for _, step := range route.Steps {
		for _, value := range step.Env {
			if strings.Contains(value, "secrets.") {
				t.Error("automatic routing job consumes a secret")
			}
		}
	}
}

func validAutomaticCredentialStep(id, condition, run string) bool {
	switch id {
	case "apply":
		return strings.HasPrefix(run, "snapforge action apply-automatic ") &&
			condition == "needs.admission.outputs.mode == 'admit' && needs.admission.outputs.run-attempt == github.run_attempt"
	case "reconcile":
		return strings.HasPrefix(run, "snapforge action reconcile-automatic ") &&
			condition == "needs.admission.outputs.mode == 'reconcile' || needs.admission.outputs.run-attempt != github.run_attempt"
	default:
		return false
	}
}
