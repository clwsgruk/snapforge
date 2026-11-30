package architecture_test

import (
	"fmt"
	"os"
	"path/filepath"
	"slices"
	"strings"
	"testing"

	"go.yaml.in/yaml/v3"
	"hegel.dev/go/hegel"
)

const hostedRunner = "ubuntu-26.04"

type workflowFile struct {
	Jobs map[string]workflowJob `yaml:"jobs"`
}

type workflowJob struct {
	RunsOn string         `yaml:"runs-on"`
	Uses   string         `yaml:"uses"`
	Steps  []workflowStep `yaml:"steps"`
}

type workflowStep struct {
	Uses string         `yaml:"uses"`
	With map[string]any `yaml:"with"`
}

func TestRepositoryWorkflowsUseUbuntu26ForEveryHostedJob(t *testing.T) {
	root := filepath.Dir(internalRoot(t))

	paths, err := filepath.Glob(filepath.Join(root, ".github", "workflows", "*.yml"))
	if err != nil {
		t.Fatalf("list workflows: %v", err)
	}

	if len(paths) == 0 {
		t.Fatal("no GitHub Actions workflows found")
	}

	for _, path := range paths {
		data, err := os.ReadFile(path)
		if err != nil {
			t.Errorf("read %s: %v", path, err)

			continue
		}

		var workflow workflowFile
		if err := yaml.Unmarshal(data, &workflow); err != nil {
			t.Errorf("parse %s: %v", path, err)

			continue
		}

		if len(workflow.Jobs) == 0 {
			t.Errorf("%s has no jobs", path)
		}

		for _, problem := range hostedRunnerProblems(workflow) {
			t.Errorf("%s: %s", filepath.Base(path), problem)
		}

		for jobName, job := range workflow.Jobs {
			for _, step := range job.Steps {
				if strings.HasPrefix(step.Uses, "actions/checkout@") && step.With["persist-credentials"] != false {
					t.Errorf("%s job %s checks out with persisted credentials", filepath.Base(path), jobName)
				}
			}
		}
	}
}

func TestHostedRunnerValidation(t *testing.T) {
	hegel.Test(t, func(ht *hegel.T) {
		workflow := workflowFile{Jobs: map[string]workflowJob{}}
		wantValid := true

		for index := range hegel.Draw(ht, hegel.Integers(1, 12)) {
			reusable := hegel.Draw(ht, hegel.Booleans())
			runner := hegel.Draw(ht, hegel.SampledFrom([]string{hostedRunner, "ubuntu-latest", "ubuntu-24.04", ""}))

			job := workflowJob{RunsOn: runner}
			if reusable {
				job.Uses = "./.github/workflows/reusable.yml"
			}

			workflow.Jobs[fmt.Sprintf("job-%d", index)] = job
			wantValid = wantValid && (reusable || runner == hostedRunner)
		}

		data, err := yaml.Marshal(workflow)
		if err != nil {
			ht.Fatalf("marshal generated workflow: %v", err)
		}

		var decoded workflowFile
		if err := yaml.Unmarshal(data, &decoded); err != nil {
			ht.Fatalf("parse generated workflow: %v", err)
		}

		problems := hostedRunnerProblems(decoded)
		if (len(problems) == 0) != wantValid {
			ht.Fatalf("runner validation = %v, want valid %t", problems, wantValid)
		}

		if !slices.IsSorted(problems) {
			ht.Fatalf("runner problems are not deterministic: %v", problems)
		}
	})
}

func hostedRunnerProblems(workflow workflowFile) []string {
	problems := []string{}

	for name, job := range workflow.Jobs {
		if job.Uses == "" && job.RunsOn != hostedRunner {
			problems = append(problems, fmt.Sprintf("hosted job %s uses runs-on %q, want %s", name, job.RunsOn, hostedRunner))
		}
	}

	slices.Sort(problems)

	return problems
}
