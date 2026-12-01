package architecture_test

import (
	"os"
	"path/filepath"
	"strings"
	"testing"

	"go.yaml.in/yaml/v3"
)

type scheduledWorkerWorkflow struct {
	On   map[string]any `yaml:"on"`
	Jobs map[string]struct {
		Uses    string `yaml:"uses"`
		If      string `yaml:"if"`
		Secrets string `yaml:"secrets"`
		Steps   []struct {
			Run  string `yaml:"run"`
			Uses string `yaml:"uses"`
		} `yaml:"steps"`
	} `yaml:"jobs"`
}

func TestRecoveryAndMeasurementWorkflowsPublishEveryOutcome(t *testing.T) {
	t.Parallel()

	for _, test := range []struct {
		filename string
		worker   string
		command  string
	}{
		{filename: "sweep.yml", worker: "recover", command: "snapforge recover"},
		{filename: "measure.yml", worker: "measure", command: "snapforge state measure"},
	} {
		t.Run(test.filename, func(t *testing.T) {
			path := filepath.Join(filepath.Dir(internalRoot(t)), ".github", "workflows", test.filename)

			data, err := os.ReadFile(path)
			if err != nil {
				t.Fatalf("read workflow: %v", err)
			}

			var workflow scheduledWorkerWorkflow
			if err := yaml.Unmarshal(data, &workflow); err != nil {
				t.Fatalf("parse workflow: %v", err)
			}

			for _, trigger := range []string{"schedule", "workflow_dispatch"} {
				if _, ok := workflow.On[trigger]; !ok {
					t.Errorf("workflow lacks %s", trigger)
				}
			}

			worker, ok := workflow.Jobs[test.worker]
			if !ok {
				t.Fatalf("workflow has no %s job", test.worker)
			}

			var foundCommand, verifiedWorker bool

			for _, step := range worker.Steps {
				if step.Uses == "./.github/actions/setup-worker" {
					verifiedWorker = true
				}

				if strings.Contains(step.Run, test.command) {
					foundCommand = true

					if !verifiedWorker {
						t.Errorf("%s job invokes %s before installing the verified worker", test.worker, test.command)
					}
				}
			}

			if !foundCommand {
				t.Errorf("%s job does not invoke %s", test.worker, test.command)
			}

			publish, ok := workflow.Jobs["publish"]
			if !ok || publish.Uses != "./.github/workflows/publish-state.yml" || publish.If != "always()" || publish.Secrets != "inherit" {
				t.Errorf("publisher job = %+v, want the reusable drain-all workflow under if: always() with secrets: inherit", publish)
			}
		})
	}
}
