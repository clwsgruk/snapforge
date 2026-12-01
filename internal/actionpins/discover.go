package actionpins

import (
	"errors"
	"fmt"
	"io/fs"
	"os"
	"path"
	"strings"
)

const workflowDirectory = ".github/workflows"

var (
	errLocalPath     = errors.New("invalid local Actions path")
	errFileType      = errors.New("expected a regular Actions file or directory without symbolic links")
	errNoDefinitions = errors.New("no workflows or action manifests found")
)

func discover(repository string) ([]reference, error) {
	root, err := os.OpenRoot(repository)
	if err != nil {
		return nil, fmt.Errorf("open controller checkout: %w", err)
	}

	defer func() { _ = root.Close() }() // Discovery has already read the files by this point.

	queue, err := definitionFiles(root)
	if err != nil {
		return nil, err
	}

	if len(queue) == 0 {
		return nil, errNoDefinitions
	}

	checked := make(map[definition]bool)

	var remote []reference

	for len(queue) != 0 {
		next := queue[0]
		queue = queue[1:]

		if checked[next] {
			continue
		}

		checked[next] = true

		refs, err := next.read(root)
		if err != nil {
			return nil, err
		}

		remote, queue, err = collectReferences(root, refs, remote, queue)
		if err != nil {
			return nil, err
		}
	}

	return remote, nil
}

type definition struct {
	file     string
	workflow bool
}

func (d definition) read(root *os.Root) ([]reference, error) {
	info, err := safeEntry(root, d.file)
	if err != nil {
		return nil, fmt.Errorf("read %q: %w", d.file, err)
	}

	if !info.Mode().IsRegular() {
		return nil, fmt.Errorf("read %q: %w", d.file, errFileType)
	}

	data, err := root.ReadFile(d.file)
	if err != nil {
		return nil, fmt.Errorf("read %q: %w", d.file, err)
	}

	return readReferences(d.file, data, d.workflow)
}

func definitionFiles(root *os.Root) ([]definition, error) {
	workflows, err := directoryEntries(root, workflowDirectory)
	if err != nil {
		return nil, fmt.Errorf("scan workflow files: %w", err)
	}

	var definitions []definition

	for _, entry := range workflows {
		filename := path.Join(workflowDirectory, entry.Name())
		if !entry.IsDir() && workflowPath(filename) {
			definitions = append(definitions, definition{file: filename, workflow: true})
		}
	}

	actions, err := actionFiles(root)
	if err != nil {
		return nil, fmt.Errorf("scan action manifests: %w", err)
	}

	return append(definitions, actions...), nil
}

func directoryEntries(root *os.Root, name string) ([]fs.DirEntry, error) {
	present, err := isDirectory(root, name)
	if err != nil || !present {
		return nil, err
	}

	return fs.ReadDir(root.FS(), name)
}

func actionFiles(root *os.Root) ([]definition, error) {
	const directory = ".github/actions"

	present, err := isDirectory(root, directory)
	if err != nil || !present {
		return nil, err
	}

	var files []definition

	err = fs.WalkDir(root.FS(), directory, func(name string, entry fs.DirEntry, walkErr error) error {
		if walkErr != nil {
			return walkErr
		}

		if !entry.IsDir() && (entry.Name() == "action.yml" || entry.Name() == "action.yaml") {
			files = append(files, definition{file: name})
		}

		return nil
	})

	return files, err
}

func isDirectory(root *os.Root, name string) (bool, error) {
	info, err := safeEntry(root, name)
	if errors.Is(err, fs.ErrNotExist) {
		return false, nil
	}

	if err != nil {
		return false, err
	}

	if !info.IsDir() {
		return false, fmt.Errorf("%q: %w", name, errFileType)
	}

	return true, nil
}

func collectReferences(root *os.Root, refs, remote []reference, queue []definition) ([]reference, []definition, error) {
	for _, ref := range refs {
		location, local := localLocation(ref.value)
		if !local {
			remote = append(remote, ref)

			continue
		}

		def, err := resolveLocal(root, ref, location)
		if err != nil {
			return nil, nil, ref.wrap(err)
		}

		queue = append(queue, def)
	}

	return remote, queue, nil
}

func localLocation(value string) (string, bool) {
	if location, ok := strings.CutPrefix(value, "./"); ok {
		return location, true
	}

	return strings.CutPrefix(value, "$/")
}

func resolveLocal(root *os.Root, ref reference, location string) (definition, error) {
	location = strings.TrimSuffix(location, "/")
	if !validLocalLocation(location) {
		return definition{}, errLocalPath
	}

	if ref.workflow {
		if !workflowPath(location) {
			return definition{}, errLocalPath
		}

		if _, err := safeEntry(root, location); err != nil {
			return definition{}, fmt.Errorf("read local workflow %q: %w", location, err)
		}

		return definition{file: location, workflow: true}, nil
	}

	return resolveManifest(root, location)
}

func resolveManifest(root *os.Root, location string) (definition, error) {
	for _, name := range []string{"action.yml", "action.yaml"} {
		file := path.Join(location, name)

		info, err := safeEntry(root, file)
		if errors.Is(err, fs.ErrNotExist) {
			continue
		}

		if err != nil {
			return definition{}, err
		}

		if !info.Mode().IsRegular() {
			return definition{}, fmt.Errorf("%q: %w", file, errFileType)
		}

		return definition{file: file}, nil
	}

	return definition{}, fmt.Errorf("no action.yml or action.yaml for %q: %w", location, fs.ErrNotExist)
}

func validLocalLocation(location string) bool {
	// An empty step path refers to a manifest at the checkout root.
	return (location == "" || fs.ValidPath(location)) && !strings.ContainsAny(location, "\\@\x00\r\n")
}

func workflowPath(file string) bool {
	ext := path.Ext(file)

	return path.Dir(file) == workflowDirectory && (ext == ".yml" || ext == ".yaml")
}

func safeEntry(root *os.Root, name string) (fs.FileInfo, error) {
	location := ""

	var info fs.FileInfo

	for element := range strings.SplitSeq(name, "/") {
		location = path.Join(location, element)

		entry, err := root.Lstat(location)
		if err != nil {
			return nil, err
		}

		if entry.Mode()&fs.ModeSymlink != 0 {
			return nil, fmt.Errorf("%q: %w", location, errFileType)
		}

		info = entry
	}

	return info, nil
}
