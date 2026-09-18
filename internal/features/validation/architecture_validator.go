package validation

import (
	"context"
	"errors"
	"fmt"
	"io/fs"
	"os"
	"slices"
	"strings"

	"go.yaml.in/yaml/v3"
)

var (
	errMissingArchitectureWorkflow = errors.New("architecture conflict cannot be verified without the workflow")
	errExternalBuildArguments      = errors.New("workflow delegates build arguments to external CI; remove the conflicting project architectures or obtain failure-specific validation of that external command")
)

// ArchitectureValidator checks the specific Snapcraft --build-on/config conflict.
// It is not proof of successful builds on every architecture.
type ArchitectureValidator struct{}

// ID identifies validation of Snapcraft architecture argument compatibility.
func (ArchitectureValidator) ID() string { return "snapcraft-architecture" }

// Validate rejects conflicting arguments or unverifiable external build commands.
func (v ArchitectureValidator) Validate(_ context.Context, input Input) (Result, error) {
	result := Result{ValidatorID: v.ID(), Status: "failed"}
	if !slices.Contains(input.RequiredValidators, v.ID()) {
		result.Status = "passed"

		return result, nil
	}

	root, err := os.OpenRoot(input.Workspace)
	if err != nil {
		return result, err
	}

	defer func() { _ = root.Close() }() // Reads complete before return.

	projectDirectory, err := snapProjectDirectory(input)
	if err != nil {
		return result, fmt.Errorf("resolve workflow Snapcraft project: %w", err)
	}

	projectRoot, err := os.OpenRoot(projectDirectory)
	if err != nil {
		return result, fmt.Errorf("open Snapcraft project: %w", err)
	}

	defer func() { _ = projectRoot.Close() }() // Configuration reads complete before return.

	data, err := projectFile(projectRoot, "snapcraft.yaml")
	if errors.Is(err, fs.ErrNotExist) {
		data, err = projectFile(projectRoot, "snap/snapcraft.yaml")
	}

	if err != nil {
		return result, fmt.Errorf("read Snapcraft architecture configuration: %w", err)
	}

	var project map[string]any

	unmarshalErr := yaml.Unmarshal(data, &project)
	if unmarshalErr != nil {
		return result, &Failure{Reason: fmt.Sprintf("parse Snapcraft architecture configuration: %v", unmarshalErr)}
	}

	if architectures, exists := project["architectures"]; !exists || architectures == nil {
		result.Status = "passed"

		return result, nil
	}

	files, err := workflowFiles(root)
	if err != nil {
		return result, err
	}

	if slices.Contains(input.RequiredValidators, v.ID()) && len(files) == 0 {
		return result, errMissingArchitectureWorkflow
	}

	for _, name := range files {
		document, err := workflowDocument(root, name)
		if err != nil {
			return result, err
		}

		err = inspectYAML(document, func(key, value string) error {
			if key == "build-on" || (key == "run" && strings.Contains(value, "--build-on")) {
				return &Failure{Reason: name + " supplies build-on while snapcraft.yaml declares architectures"}
			}

			if key == "uses" && strings.Contains(strings.ToLower(value), "snapcrafters/ci") {
				return fmt.Errorf("%w: %s", errExternalBuildArguments, name)
			}

			return nil
		})
		if err != nil {
			return result, err
		}
	}

	result.Status = "passed"

	return result, nil
}
