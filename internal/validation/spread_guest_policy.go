package validation

import (
	"archive/tar"
	"bytes"
	"context"
	"errors"
	"fmt"
	"io"
	"io/fs"
	"os"
	"os/exec"
	"path/filepath"
	"regexp"
	"slices"
	"strings"

	"go.yaml.in/yaml/v3"
)

var errGuestSpreadPolicy = errors.New("spread configuration requires manual validation outside the hosted guest policy")

var guestSpreadUbuntu = regexp.MustCompile(`^ubuntu-([0-9]{2}\.[0-9]{2})(?:-64)?$`)

const guestSpreadArtifact = ".snapforge-validated.snap"

// The Craft application converts its test file to canonical Spread config.
// canonical/spread's project.go evaluates HOST substitutions, runner.go runs
// repack and passes include entries to local tar, and adhoc.go runs allocation
// hooks on the host. The ordinary prepare/execute/restore scripts are sent to
// the nested guest by runner.go. Accept only that audited configuration surface.
func guestSpreadConfig(project string) (map[string]*yaml.Node, error) {
	root, err := os.OpenRoot(project)
	if err != nil {
		return nil, err
	}
	defer func() { _ = root.Close() }() // Reads complete before return.

	var config map[string]*yaml.Node

	for _, name := range []string{"snapcraft-test.yaml", "spread.yaml"} {
		data, err := projectFile(root, name)
		if errors.Is(err, fs.ErrNotExist) {
			continue
		}

		if err != nil {
			return nil, errGuestSpreadPolicy
		}

		parsed, err := checkGuestSpreadProject(root, data)
		if err != nil {
			return nil, err
		}

		if config == nil {
			config = parsed
		}
	}

	if config != nil {
		if _, err := root.Lstat("spread/.extension"); !errors.Is(err, fs.ErrNotExist) {
			return nil, fmt.Errorf("%w: project-provided Spread launcher", errGuestSpreadPolicy)
		}
	}

	return config, nil
}

func checkGuestSpreadProject(root *os.Root, data []byte) (map[string]*yaml.Node, error) {
	const (
		projectFields = "project backends suites exclude prepare restore debug prepare-each restore-each debug-each kill-timeout"
		suiteFields   = "summary systems environment prepare restore debug prepare-each restore-each debug-each kill-timeout"
	)

	config, err := spreadDocument(data, projectFields)
	if err != nil {
		return nil, err
	}

	if _, err := guestSpreadSystems(config["backends"]); err != nil {
		return nil, err
	}

	suites, err := spreadMapping(config["suites"], "")
	if err != nil || len(suites) == 0 {
		return nil, errGuestSpreadPolicy
	}

	for name, suite := range suites {
		if _, err := spreadMapping(suite, suiteFields); err != nil {
			return nil, err
		}

		if err := checkGuestSpreadSuite(root, name); err != nil {
			return nil, err
		}
	}

	return config, nil
}

type guestSpreadSystem struct {
	Image   string `yaml:"image"`
	Workers int    `yaml:"workers"`
}

func guestSpreadSystems(node *yaml.Node) ([]map[string]guestSpreadSystem, error) {
	backends, err := spreadMapping(node, "craft")
	if err != nil {
		return nil, err
	}

	backend, err := spreadMapping(backends["craft"], "type systems")
	if err != nil || backend["type"] != nil && backend["type"].Value != "craft" {
		return nil, errGuestSpreadPolicy
	}

	systems := backend["systems"]
	if systems == nil || systems.Kind != yaml.SequenceNode || len(systems.Content) == 0 {
		return nil, errGuestSpreadPolicy
	}

	result := make([]map[string]guestSpreadSystem, 0, len(systems.Content))
	for _, system := range systems.Content {
		name := system.Value
		workers := 1

		if system.Kind != yaml.ScalarNode || system.Tag != "!!str" {
			options, err := spreadMapping(system, "")
			if err != nil || len(options) != 1 {
				return nil, errGuestSpreadPolicy
			}

			for key, option := range options {
				name = key

				if option.Tag == "!!null" {
					continue
				}

				fields, err := spreadMapping(option, "workers")
				if err != nil {
					return nil, err
				}

				if count := fields["workers"]; count != nil {
					if count.Decode(&workers) != nil || workers < 1 {
						return nil, errGuestSpreadPolicy
					}
				}
			}
		}

		series := guestSpreadUbuntu.FindStringSubmatch(name)
		if len(series) != 2 {
			return nil, errGuestSpreadPolicy
		}

		result = append(result, map[string]guestSpreadSystem{name: {Image: "ubuntu:" + series[1], Workers: workers}})
	}

	return result, nil
}

func prepareGuestSpread(ctx context.Context, project, output string) (string, error) {
	config, err := guestSpreadConfig(project)
	if err != nil || config == nil {
		return "", err
	}

	if relative, err := filepath.Rel(project, output); err != nil || filepath.IsLocal(relative) {
		return "", fmt.Errorf("%w: test staging directory overlaps the build", errGuestSpreadPolicy)
	}

	root, err := os.MkdirTemp(output, "guest-spread-")
	if err != nil {
		return "", err
	}

	workspace := filepath.Join(root, "workspace")

	command := exec.CommandContext(ctx, "/usr/bin/cp", "-a", "--", project, workspace)
	if err := command.Run(); err != nil {
		_ = os.RemoveAll(root) // The failed, private staging tree has no external consumers.

		return "", fmt.Errorf("copy the candidate for nested Spread: %w", err)
	}

	if err := writeGuestSpread(ctx, root, workspace); err != nil {
		_ = os.RemoveAll(root) // The failed, private staging tree has no external consumers.

		return "", err
	}

	return root, nil
}

func writeGuestSpread(ctx context.Context, root, workspace string) error {
	config, err := guestSpreadConfig(workspace)
	if err != nil || config == nil {
		return errGuestSpreadPolicy
	}

	systems, err := guestSpreadSystems(config["backends"])
	if err != nil {
		return err
	}

	excludes, err := guestSpreadExcludes(ctx, root, config["exclude"])
	if err != nil {
		return err
	}

	generated := map[string]any{
		"project": "snapforge-test", "path": "/root/proj", "reroot": "workspace",
		"backends":    map[string]any{"craft": map[string]any{"type": "lxd", "systems": systems}},
		"environment": map[string]string{"PROJECT_PATH": "/root/proj", "CRAFT_ARTIFACT": "/root/proj/" + guestSpreadArtifact},
		"include":     []string{"."}, "exclude": excludes,
	}

	for _, field := range []string{
		"suites", "prepare", "restore", "debug", "prepare-each", "restore-each", "debug-each", "kill-timeout",
	} {
		if value := config[field]; value != nil {
			generated[field] = value
		}
	}

	data, err := yaml.Marshal(generated)
	if err != nil {
		return err
	}

	return os.WriteFile(filepath.Join(root, "spread.yaml"), data, 0o600)
}

func guestSpreadExcludes(ctx context.Context, root string, node *yaml.Node) ([]string, error) {
	if node == nil || node.Tag == "!!null" || node.Kind == yaml.SequenceNode && len(node.Content) == 0 {
		return []string{".git", ".tox"}, nil
	}

	if node.Kind != yaml.SequenceNode {
		return nil, errGuestSpreadPolicy
	}

	patterns := make([]string, 0, len(node.Content))
	arguments := []string{"--create", "--file=-", "--exclude=.spread-reuse.*"}

	for _, value := range node.Content {
		if value.Kind != yaml.ScalarNode || value.Tag != "!!str" || strings.ContainsRune(value.Value, '$') {
			return nil, fmt.Errorf("%w: exclude patterns must be literal strings", errGuestSpreadPolicy)
		}

		patterns = append(patterns, value.Value)
		arguments = append(arguments, "--exclude="+value.Value)
	}

	// Exercise the same GNU tar matching and dot operand used by Spread.
	// The empty probe uses the exact name at the root of the real archive.
	probe, err := os.MkdirTemp(root, ".artifact-probe-")
	if err != nil {
		return nil, err
	}
	defer func() { _ = os.RemoveAll(probe) }() // The probe is disposable and never packed for a guest.

	if err := os.WriteFile(filepath.Join(probe, guestSpreadArtifact), nil, 0o600); err != nil {
		return nil, err
	}

	command := exec.CommandContext(ctx, "/usr/bin/tar", append(arguments, "--", ".")...)
	command.Dir = probe
	command.Env = []string{"LC_ALL=C", "PATH=/usr/bin:/bin"}

	contents, err := command.Output()
	if err != nil {
		return nil, fmt.Errorf("check Spread exclude patterns: %w", err)
	}

	archive := tar.NewReader(bytes.NewReader(contents))
	for {
		header, err := archive.Next()
		if errors.Is(err, io.EOF) {
			return nil, fmt.Errorf("%w: an exclude pattern removes the validated snap", errGuestSpreadPolicy)
		}

		if err != nil {
			return nil, err
		}

		if strings.TrimPrefix(header.Name, "./") == guestSpreadArtifact && header.Typeflag == tar.TypeReg {
			return patterns, nil
		}
	}
}

func stageGuestSpreadArtifact(root, artifact string) error {
	source, err := os.Open(artifact)
	if err != nil {
		return err
	}
	defer func() { _ = source.Close() }() // Data is consumed before return.

	staged, err := os.OpenFile(filepath.Join(root, "workspace", guestSpreadArtifact), os.O_CREATE|os.O_EXCL|os.O_WRONLY, 0o600)
	if err != nil {
		return err
	}

	_, copyErr := io.Copy(staged, source)

	return errors.Join(copyErr, staged.Close())
}

func checkGuestSpreadSuite(root *os.Root, name string) error {
	const taskFields = "summary details systems backends variants environment samples prepare restore execute debug artifacts warn-timeout kill-timeout priority manual"

	suite := strings.TrimSuffix(name, "/")
	if !strings.HasSuffix(name, "/") || !filepath.IsLocal(suite) || filepath.Clean(suite) != suite || suite == "." {
		return errGuestSpreadPolicy
	}

	path := ""
	for component := range strings.SplitSeq(suite, "/") {
		path = filepath.Join(path, component)
		if info, err := root.Lstat(path); err != nil || !info.IsDir() {
			return errGuestSpreadPolicy
		}
	}

	directory, err := root.Open(suite)
	if err != nil {
		return errGuestSpreadPolicy
	}
	defer func() { _ = directory.Close() }() // Entries are checked before returning.

	entries, err := directory.ReadDir(1025)
	if err != nil && !errors.Is(err, io.EOF) || len(entries) > 1024 {
		return errGuestSpreadPolicy
	}

	for _, entry := range entries {
		// Spread follows symlinked task directories. Refuse a directory we
		// cannot inspect as a regular candidate-owned path.
		if entry.Type()&fs.ModeSymlink != 0 {
			info, err := root.Stat(filepath.Join(suite, entry.Name()))
			if err != nil || info.IsDir() {
				return errGuestSpreadPolicy
			}
		}

		if !entry.IsDir() {
			continue
		}

		data, err := projectFile(root, filepath.Join(suite, entry.Name(), "task.yaml"))
		if errors.Is(err, fs.ErrNotExist) {
			continue
		}

		if err != nil {
			return errGuestSpreadPolicy
		}

		if _, err := spreadDocument(data, taskFields); err != nil {
			return err
		}
	}

	return nil
}

func spreadDocument(data []byte, fields string) (map[string]*yaml.Node, error) {
	var document yaml.Node

	decoder := yaml.NewDecoder(bytes.NewReader(data))
	if err := decoder.Decode(&document); err != nil || len(document.Content) != 1 || !safeSpreadScalars(&document) {
		return nil, errGuestSpreadPolicy
	}

	if err := decoder.Decode(new(yaml.Node)); !errors.Is(err, io.EOF) {
		return nil, errGuestSpreadPolicy
	}

	return spreadMapping(document.Content[0], fields)
}

func safeSpreadScalars(node *yaml.Node) bool {
	if node.Kind == yaml.AliasNode || node.Kind == yaml.ScalarNode && strings.Contains(node.Value, "HOST:") {
		return false
	}

	if node.Kind == yaml.ScalarNode && !slices.Contains([]string{"!!str", "!!null", "!!int", "!!bool"}, node.Tag) {
		return false
	}

	for _, child := range node.Content {
		if !safeSpreadScalars(child) {
			return false
		}
	}

	return true
}

func spreadMapping(node *yaml.Node, fields string) (map[string]*yaml.Node, error) {
	if node == nil || node.Kind != yaml.MappingNode {
		return nil, errGuestSpreadPolicy
	}

	values := make(map[string]*yaml.Node, len(node.Content)/2)
	allowed := strings.Fields(fields)

	for index := 0; index < len(node.Content); index += 2 {
		key := node.Content[index]
		if key.Kind != yaml.ScalarNode || key.Tag != "!!str" || values[key.Value] != nil ||
			len(allowed) > 0 && !slices.Contains(allowed, key.Value) {
			return nil, fmt.Errorf("%w: unexpected or duplicate field", errGuestSpreadPolicy)
		}

		values[key.Value] = node.Content[index+1]
	}

	return values, nil
}
