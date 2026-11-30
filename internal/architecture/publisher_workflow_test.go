package architecture_test

import (
	"os"
	"path/filepath"
	"regexp"
	"testing"

	"go.yaml.in/yaml/v3"
)

type publisherWorkflow struct {
	On          map[string]any    `yaml:"on"`
	Permissions map[string]string `yaml:"permissions"`
	Concurrency struct {
		Group            string `yaml:"group"`
		Queue            string `yaml:"queue"`
		CancelInProgress bool   `yaml:"cancel-in-progress"`
	} `yaml:"concurrency"`
	Jobs map[string]struct {
		RunsOn      string `yaml:"runs-on"`
		Environment string `yaml:"environment"`
		Steps       []struct {
			Uses string         `yaml:"uses"`
			Run  string         `yaml:"run"`
			With map[string]any `yaml:"with"`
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
	publishCommand := regexp.MustCompile(`snapforge"? publish(?: |$)`)
	foundToken, foundPublish := false, false

	for name, job := range workflow.Jobs {
		if job.RunsOn != "ubuntu-26.04" || job.Environment != "data-publisher" {
			t.Errorf("job %s runs on %q in environment %q", name, job.RunsOn, job.Environment)
		}

		for _, step := range job.Steps {
			if pinnedAppToken.MatchString(step.Uses) {
				foundToken = true

				if step.With["permission-contents"] != "write" || step.With["permission-actions"] != "read" {
					t.Errorf("publisher App permissions = %v", step.With)
				}
			}

			if publishCommand.MatchString(step.Run) {
				foundPublish = true
			}
		}
	}

	if !foundToken {
		t.Error("publisher App token action is absent or not pinned by full SHA")
	}

	if !foundPublish {
		t.Error("publisher workflow does not invoke snapforge publish")
	}
}
