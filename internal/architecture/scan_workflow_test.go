package architecture_test

import (
	"fmt"
	"os"
	"path/filepath"
	"strings"
	"testing"

	"go.yaml.in/yaml/v3"
)

type scanWorkflowStep struct {
	ID   string            `yaml:"id"`
	Env  map[string]string `yaml:"env"`
	Run  string            `yaml:"run"`
	With map[string]string `yaml:"with"`
}

type scanWorkflow struct {
	Jobs map[string]struct {
		If      string             `yaml:"if"`
		With    map[string]string  `yaml:"with"`
		Outputs map[string]string  `yaml:"outputs"`
		Steps   []scanWorkflowStep `yaml:"steps"`
	} `yaml:"jobs"`
}

func TestScanWorkflowsRequireProducerAttemptAndEventConfirmation(t *testing.T) {
	t.Parallel()

	for _, test := range []struct {
		file     string
		producer string
		step     string
		upload   string
		routes   []string
	}{
		{
			file: "monitor.yml", producer: "reconcile", step: "coverage", upload: "coverage-upload",
			routes: []string{"route-repairs", "route-auto-effects"},
		},
		{
			file: "classify.yml", producer: "classify", step: "work", upload: "upload",
			routes: []string{"route-classified"},
		},
	} {
		t.Run(test.file, func(t *testing.T) {
			checkScanWorkflowProvenance(t, test.file, test.producer, test.step, test.upload, test.routes)
		})
	}
}

func checkScanWorkflowProvenance(t *testing.T, filename, producer, step, upload string, routes []string) {
	t.Helper()

	data, err := os.ReadFile(filepath.Join(filepath.Dir(internalRoot(t)), ".github", "workflows", filename))
	if err != nil {
		t.Fatalf("read %s: %v", filename, err)
	}

	var workflow scanWorkflow

	if err := yaml.Unmarshal(data, &workflow); err != nil {
		t.Fatalf("decode %s: %v", filename, err)
	}

	jobs := workflow.Jobs
	producerOutputs := jobs[producer].Outputs
	eventOutput := fmt.Sprintf("needs.%s.outputs.event-id", producer)
	attemptOutput := fmt.Sprintf("${{ needs.%s.outputs.run-attempt }}", producer)

	if producerOutputs["run-attempt"] != fmt.Sprintf("${{ steps.%s.outputs.run-attempt }}", step) ||
		!strings.Contains(producerOutputs["event-id"], fmt.Sprintf("steps.%s.outcome == 'success'", upload)) ||
		jobs["publish"].With["producer_run_attempt"] != attemptOutput ||
		jobs["publish"].With["producer_event_id"] != "${{ "+eventOutput+" }}" {
		t.Fatal("publish must receive the uploaded producer event and its recorded attempt")
	}

	for _, route := range routes {
		job := jobs[route]
		if !strings.Contains(job.If, eventOutput+" != ''") ||
			!strings.Contains(job.If, "needs.publish.outputs.confirmed-event-id == "+eventOutput) {
			t.Errorf("%s can run without confirmation of the producer event", route)
		}

		if route != "route-repairs" {
			checkScanWorkflowEffectAttempt(t, route, attemptOutput, job.Steps)
		}
	}

	if producer == "classify" {
		checkClassificationProviderScope(t, jobs[producer].Steps)
	} else {
		checkMonitorRetryDownload(t, jobs["discover"].Steps)
	}
}

func checkScanWorkflowEffectAttempt(t *testing.T, route, attemptOutput string, steps []scanWorkflowStep) {
	t.Helper()

	for _, step := range steps {
		if !strings.Contains(step.Run, "--kind automatic-effect") {
			continue
		}

		if step.Env["SOURCE_RUN_ATTEMPT"] != attemptOutput || !strings.Contains(step.Run, "--source-run-attempt") {
			t.Errorf("%s does not route effects for the recorded attempt", route)
		}

		return
	}

	t.Errorf("%s does not invoke automatic-effect dispatch", route)
}

func checkClassificationProviderScope(t *testing.T, steps []scanWorkflowStep) {
	t.Helper()

	var credentialSteps int

	for _, step := range steps {
		if !strings.Contains(step.Env["SNAPFORGE_OPENROUTER_SECRET"], "secrets.OPENROUTER_API_KEY") {
			continue
		}

		credentialSteps++

		if step.ID != "provider" || !strings.Contains(step.Run, "snapforge agent start-provider") {
			t.Errorf("classification provider key is available in step %q", step.ID)
		}
	}

	if credentialSteps != 1 {
		t.Errorf("classification provider key is available to %d steps, want 1", credentialSteps)
	}
}

func checkMonitorRetryDownload(t *testing.T, steps []scanWorkflowStep) {
	t.Helper()

	for _, step := range steps {
		if step.ID != "prior-discovery" {
			continue
		}

		if step.With["github-token"] != "${{ github.token }}" ||
			step.With["repository"] != "${{ github.repository }}" ||
			step.With["run-id"] != "${{ github.run_id }}" {
			t.Error("prior discovery download must read all artifacts for the current workflow run")
		}

		return
	}

	t.Error("monitor has no prior discovery artifact download")
}
