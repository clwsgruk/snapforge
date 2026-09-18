package validation

import (
	"context"
	"errors"
	"os"
	"path/filepath"
	"slices"
	"strings"
)

var errMissingWorkflowRunner = errors.New("workflow validation runner is unavailable")

// WorkflowValidator checks workflow syntax/expressions and retired artifact uses.
// It does not execute workflow scripts or publish anything.
type WorkflowValidator struct{ Runner CommandRunner }

// ID identifies the workflow-specific validation capability.
func (WorkflowValidator) ID() string { return "github-workflow" }

// Preflight checks that the dedicated runner provides actionlint before an agent runs.
func (v WorkflowValidator) Preflight(ctx context.Context) error {
	return checkTools(ctx, v.Runner, "actionlint")
}

// Validate checks all current workflows, including agent edits, not just snap packing.
func (v WorkflowValidator) Validate(ctx context.Context, input Input) (Result, error) {
	result := Result{ValidatorID: v.ID(), Status: "failed"}

	root, err := os.OpenRoot(input.Workspace)
	if err != nil {
		return result, err
	}

	defer func() { _ = root.Close() }() // File read results remain authoritative.

	files, err := workflowFiles(root)
	if err != nil {
		return result, err
	}

	if (slices.Contains(input.RequiredValidators, v.ID()) && len(files) == 0) ||
		(len(input.RequiredValidators) > 0 && input.WorkflowPath != "" && !slices.Contains(files, input.WorkflowPath)) {
		return result, &Failure{Reason: "the failed workflow must remain present for validation"}
	}

	arguments := []string{"-shellcheck=", "-pyflakes=", "-oneline"}

	for _, name := range files {
		document, err := workflowDocument(root, name)
		if err != nil {
			return result, err
		}

		inspectYAMLErr := inspectYAML(document, func(key, value string) error {
			if key == "uses" && strings.ToLower(value) == "actions/upload-artifact@v3" {
				return &Failure{Reason: name + " still uses retired actions/upload-artifact@v3"}
			}

			return nil
		})
		if inspectYAMLErr != nil {
			return result, inspectYAMLErr
		}

		arguments = append(arguments, filepath.Join(input.Workspace, name))
	}

	if len(files) == 0 {
		result.Status = "passed"

		return result, nil
	}

	if v.Runner == nil {
		result.Status = "unavailable"

		return result, errMissingWorkflowRunner
	}

	log := filepath.Join(input.OutputDir, "actionlint.log")
	exit, duration, err := v.Runner.Run(ctx, Command{Name: "actionlint", Arguments: arguments, Directory: input.Workspace, LogPath: log})

	result.Commands = []CommandResult{{Name: "actionlint (workflow syntax and expressions)", ExitCode: exit, DurationMS: duration.Milliseconds(), LogPath: log}}
	if err != nil || exit != 0 {
		return result, commandFailure("actionlint", exit, err)
	}

	result.Status = "passed"

	return result, nil
}
