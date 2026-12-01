package architecture_test

import (
	"os"
	"path/filepath"
	"regexp"
	"testing"

	"go.yaml.in/yaml/v3"
)

type publisherWorkflow struct {
	On map[string]struct {
		Outputs map[string]struct {
			Value string `yaml:"value"`
		} `yaml:"outputs"`
	} `yaml:"on"`
	Permissions map[string]string `yaml:"permissions"`
	Concurrency struct {
		Group            string `yaml:"group"`
		Queue            string `yaml:"queue"`
		CancelInProgress bool   `yaml:"cancel-in-progress"`
	} `yaml:"concurrency"`
	Jobs map[string]struct {
		RunsOn      string            `yaml:"runs-on"`
		Environment string            `yaml:"environment"`
		Outputs     map[string]string `yaml:"outputs"`
		Steps       []struct {
			ID   string            `yaml:"id"`
			If   string            `yaml:"if"`
			Uses string            `yaml:"uses"`
			Run  string            `yaml:"run"`
			With map[string]any    `yaml:"with"`
			Env  map[string]string `yaml:"env"`
		} `yaml:"steps"`
	} `yaml:"jobs"`
}

func TestPublisherWorkflowSecurityContract(t *testing.T) {
	t.Parallel()
	path := filepath.Join(filepath.Dir(internalRoot(t)), ".github", "workflows", "publish-state.yml")

	data, err := os.ReadFile(path)
	if err != nil {
		t.Fatalf("read publisher workflow: %v", err)
	}

	var workflow publisherWorkflow
	if err := yaml.Unmarshal(data, &workflow); err != nil {
		t.Fatalf("parse publisher workflow: %v", err)
	}

	for _, trigger := range []string{"workflow_call", "workflow_dispatch"} {
		if _, ok := workflow.On[trigger]; !ok {
			t.Errorf("publisher workflow lacks %s", trigger)
		}
	}

	if output := workflow.On["workflow_call"].Outputs["confirmed-event-id"]; output.Value != "${{ jobs.publish.outputs.confirmed-event-id }}" {
		t.Errorf("publisher workflow confirmation output = %q", output.Value)
	}

	if workflow.Concurrency.Group != "snapforge-data-writer" || workflow.Concurrency.Queue != "max" || workflow.Concurrency.CancelInProgress {
		t.Errorf("publisher concurrency = %+v", workflow.Concurrency)
	}

	if len(workflow.Permissions) != 1 || workflow.Permissions["contents"] != "read" {
		t.Errorf("publisher GITHUB_TOKEN permissions = %v; API access must use the App token", workflow.Permissions)
	}

	if len(workflow.Jobs) != 1 {
		t.Fatalf("publisher jobs = %d, want 1", len(workflow.Jobs))
	}

	pinnedAppToken := regexp.MustCompile(`^actions/create-github-app-token@[0-9a-f]{40}$`)
	stateCommand := regexp.MustCompile(`snapforge state (publish|confirm|bootstrap)(?: |$)`)
	stateInvocations := make(map[string]int)
	foundToken := false

	for name, job := range workflow.Jobs {
		if job.RunsOn != "ubuntu-26.04" || job.Environment != "data-publisher" {
			t.Errorf("job %s runs on %q in environment %q", name, job.RunsOn, job.Environment)
		}

		if job.Outputs["confirmed-event-id"] != "${{ steps.confirm.outputs.confirmed-event-id }}" {
			t.Errorf("publisher job outputs = %v, want the exact confirmation output", job.Outputs)
		}

		for _, step := range job.Steps {
			if pinnedAppToken.MatchString(step.Uses) {
				foundToken = true

				if step.With["permission-contents"] != "write" || step.With["permission-actions"] != "read" {
					t.Errorf("publisher App permissions = %v", step.With)
				}
			}

			invocation := stateCommand.FindStringSubmatch(step.Run)

			token, hasToken := step.Env["SNAPFORGE_PUBLISHER_TOKEN"]
			if len(invocation) == 0 {
				if hasToken {
					t.Error("publisher token is available outside a publisher state command")
				}

				continue
			}

			stateInvocations[invocation[1]]++

			if token != "${{ steps.app-token.outputs.token }}" {
				t.Errorf("state %s must use the pinned publisher App token", invocation[1])
			}

			if invocation[1] == "confirm" && (step.ID != "confirm" || step.If != "inputs.producer_event_id != ''") {
				t.Error("producer confirmation must run only for a requested event")
			}
		}
	}

	if !foundToken {
		t.Error("publisher App token action is absent or not pinned by full SHA")
	}

	for _, verb := range []string{"publish", "confirm", "bootstrap"} {
		if stateInvocations[verb] != 1 {
			t.Errorf("snapforge state %s invocations = %d, want 1", verb, stateInvocations[verb])
		}
	}
}
