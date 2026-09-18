package validation

import (
	"errors"
	"fmt"
	"os"
	"path/filepath"
	"strings"
)

var (
	errInvalidProjectRoot      = errors.New("workflow Snapcraft project root must be a literal path within the checkout")
	errAmbiguousProject        = errors.New("workflow selects multiple Snapcraft projects; validation requires an unambiguous project")
	errInvalidProjectDirectory = errors.New("snapcraft project must be an existing directory without symlinks")
	errProjectNotDirectory     = errors.New("snapcraft project root must identify a directory")
)

// snapProjectDirectory resolves the literal Snapcraft project selected by the
// failed workflow. It never guesses between projects in a multi-snap repository.
func snapProjectDirectory(input Input) (string, error) {
	if input.WorkflowPath == "" {
		return input.Workspace, nil
	}

	root, err := os.OpenRoot(input.Workspace)
	if err != nil {
		return "", err
	}

	defer func() { _ = root.Close() }() // Workflow reads finish before returning the path.

	document, err := workflowDocument(root, input.WorkflowPath)
	if err != nil {
		return "", err
	}

	project := ""

	err = inspectYAML(document, func(key, value string) error {
		if key != "snapcraft-project-root" {
			return nil
		}

		value = strings.TrimSpace(value)
		if value == "" || strings.Contains(value, "${{") || !filepath.IsLocal(value) {
			return errInvalidProjectRoot
		}

		value = filepath.Clean(value)
		if project != "" && project != value {
			return errAmbiguousProject
		}

		project = value

		return nil
	})
	if err != nil {
		return "", err
	}

	if project == "" {
		return input.Workspace, nil
	}

	path := filepath.Join(input.Workspace, project)

	resolved, err := filepath.EvalSymlinks(path)
	if err != nil || resolved != path {
		return "", fmt.Errorf("%w: %s", errInvalidProjectDirectory, project)
	}

	info, err := os.Stat(path)
	if err != nil {
		return "", err
	}

	if !info.IsDir() {
		return "", errProjectNotDirectory
	}

	return path, nil
}
