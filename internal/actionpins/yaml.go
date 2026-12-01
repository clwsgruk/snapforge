package actionpins

import (
	"bytes"
	"errors"
	"fmt"
	"io"
	"strings"

	"go.yaml.in/yaml/v3"
)

var (
	errShape     = errors.New("unexpected YAML shape in Actions metadata")
	errDocuments = errors.New("expected one YAML document")
	errMergeKey  = errors.New("YAML merge keys in dependency-bearing metadata are unsupported")
	errDuplicate = errors.New("duplicate field in dependency-bearing metadata")
)

type reference struct {
	file     string
	line     int
	value    string
	workflow bool
}

func (r reference) wrap(err error) error {
	return fmt.Errorf("%q:%d: %w", r.file, r.line, err)
}

func readReferences(file string, data []byte, workflow bool) ([]reference, error) {
	decoder := yaml.NewDecoder(bytes.NewReader(data))

	var document yaml.Node
	if err := decoder.Decode(&document); err != nil {
		return nil, fmt.Errorf("parse %q: %w", file, err)
	}

	if err := decoder.Decode(new(yaml.Node)); !errors.Is(err, io.EOF) {
		return nil, fmt.Errorf("parse %q: %w", file, errDocuments)
	}

	if len(document.Content) != 1 {
		return nil, fmt.Errorf("parse %q: %w", file, errDocuments)
	}

	s := yamlSource{file: file}
	if workflow {
		return s.workflow(document.Content[0])
	}

	return s.action(document.Content[0])
}

type yamlSource struct {
	file string
}

func (s yamlSource) workflow(document *yaml.Node) ([]reference, error) {
	jobs, err := s.field(document, "jobs")
	if err != nil {
		return nil, err
	}

	jobMap := resolved(jobs)

	if jobMap == nil || jobMap.Kind != yaml.MappingNode {
		return nil, s.errorAt(document, "jobs", errShape)
	}

	var refs []reference

	for index := 0; index < len(jobMap.Content); index += 2 {
		name := jobMap.Content[index]
		if name.Tag != "!!str" {
			return nil, s.errorAt(name, "job name", errShape)
		}

		jobRefs, err := s.job(jobMap.Content[index+1])
		if err != nil {
			return nil, err
		}

		refs = append(refs, jobRefs...)
	}

	return refs, nil
}

func (s yamlSource) job(job *yaml.Node) ([]reference, error) {
	call, err := s.use(job, true)
	if err != nil {
		return nil, err
	}

	refs, err := s.steps(job)
	if err != nil {
		return nil, err
	}

	if call != nil {
		refs = append(refs, *call)
	}

	return refs, nil
}

func (s yamlSource) action(document *yaml.Node) ([]reference, error) {
	runs, err := s.field(document, "runs")
	if err != nil {
		return nil, err
	}

	using, err := s.field(runs, "using")
	if err != nil {
		return nil, err
	}

	kind := resolved(using)
	if kind == nil || kind.Kind != yaml.ScalarNode {
		return nil, s.errorAt(runs, "using", errShape)
	}

	if strings.EqualFold(kind.Value, "composite") {
		return s.steps(runs)
	}

	return nil, nil
}

func (s yamlSource) steps(owner *yaml.Node) ([]reference, error) {
	field, err := s.field(owner, "steps")
	if err != nil || field == nil {
		return nil, err
	}

	steps := resolved(field)
	if steps == nil || steps.Kind != yaml.SequenceNode {
		return nil, s.errorAt(field, "steps", errShape)
	}

	var refs []reference

	for _, step := range steps.Content {
		ref, err := s.use(step, false)
		if err != nil {
			return nil, err
		}

		if ref != nil {
			refs = append(refs, *ref)
		}
	}

	return refs, nil
}

func (s yamlSource) use(owner *yaml.Node, workflow bool) (*reference, error) {
	field, err := s.field(owner, "uses")
	if err != nil || field == nil {
		return nil, err
	}

	value := resolved(field)
	if value == nil || value.Kind != yaml.ScalarNode || value.Tag != "!!str" || value.Value == "" {
		return nil, s.errorAt(field, "uses", errShape)
	}

	return &reference{file: s.file, line: field.Line, value: value.Value, workflow: workflow}, nil
}

func (s yamlSource) field(owner *yaml.Node, key string) (*yaml.Node, error) {
	mapping := resolved(owner)
	if mapping == nil || mapping.Kind != yaml.MappingNode {
		return nil, s.errorAt(owner, key, errShape)
	}

	var field *yaml.Node

	for index := 0; index < len(mapping.Content); index += 2 {
		name := mapping.Content[index]
		if name.Tag == "!!merge" {
			return nil, s.errorAt(name, key, errMergeKey)
		}

		if !strings.EqualFold(name.Value, key) {
			continue
		}

		if field != nil {
			return nil, s.errorAt(name, key, errDuplicate)
		}

		field = mapping.Content[index+1]
	}

	return field, nil
}

func (s yamlSource) errorAt(node *yaml.Node, key string, err error) error {
	line := 1
	if node != nil {
		line = node.Line
	}

	return fmt.Errorf("%q:%d: %s: %w", s.file, line, key, err)
}

func resolved(node *yaml.Node) *yaml.Node {
	if node != nil && node.Kind == yaml.AliasNode {
		return node.Alias
	}

	return node
}
