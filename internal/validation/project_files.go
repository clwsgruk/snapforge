package validation

import (
	"errors"
	"fmt"
	"io"
	"io/fs"
	"os"
	"path/filepath"
	"strings"

	"go.yaml.in/yaml/v3"
)

var (
	errInvalidValidationFile = errors.New("unsafe or oversized validation file")
	errWorkflowFileLimit     = errors.New("more than 100 workflow files require manual validation")
	errYAMLAlias             = errors.New("YAML aliases require manual validation")
)

// projectFile reads bounded regular files without permitting symlink traversal
// outside the checkout. Repository contents are agent-controlled input.
func projectFile(root *os.Root, name string) ([]byte, error) {
	info, err := root.Lstat(name)
	if err != nil {
		return nil, err
	}

	if !info.Mode().IsRegular() || info.Size() > 1<<20 {
		return nil, fmt.Errorf("%w %s", errInvalidValidationFile, name)
	}

	file, err := root.Open(name)
	if err != nil {
		return nil, err
	}

	defer func() { _ = file.Close() }() // The complete bounded read determines the result.

	return io.ReadAll(io.LimitReader(file, 1<<20))
}

func workflowFiles(root *os.Root) ([]string, error) {
	directory, err := root.Open(".github/workflows")
	if errors.Is(err, fs.ErrNotExist) {
		return nil, nil
	}

	if err != nil {
		return nil, err
	}

	defer func() { _ = directory.Close() }() // Entries are copied before return.

	entries, err := directory.ReadDir(101)
	if err != nil && !errors.Is(err, io.EOF) {
		return nil, err
	}

	if len(entries) > 100 {
		return nil, errWorkflowFileLimit
	}

	files := []string{}

	for _, entry := range entries {
		if entry.IsDir() {
			continue
		}

		if extension := filepath.Ext(entry.Name()); extension == ".yml" || extension == ".yaml" {
			files = append(files, filepath.Join(".github/workflows", entry.Name()))
		}
	}

	return files, nil
}

func workflowDocument(root *os.Root, name string) (*yaml.Node, error) {
	data, err := projectFile(root, name)
	if err != nil {
		return nil, err
	}

	var node yaml.Node

	unmarshalErr := yaml.Unmarshal(data, &node)
	if unmarshalErr != nil {
		return nil, &Failure{Reason: fmt.Sprintf("parse %s: %v", name, unmarshalErr)}
	}

	return &node, nil
}

func inspectYAML(node *yaml.Node, visit func(string, string) error) error {
	if node.Kind == yaml.AliasNode {
		return errYAMLAlias
	}

	if node.Kind == yaml.MappingNode {
		for index := 0; index+1 < len(node.Content); index += 2 {
			if node.Content[index+1].Kind == yaml.ScalarNode {
				visitErr := visit(strings.ToLower(node.Content[index].Value), node.Content[index+1].Value)
				if visitErr != nil {
					return visitErr
				}
			}
		}
	}

	for _, child := range node.Content {
		inspectYAMLErr := inspectYAML(child, visit)
		if inspectYAMLErr != nil {
			return inspectYAMLErr
		}
	}

	return nil
}
