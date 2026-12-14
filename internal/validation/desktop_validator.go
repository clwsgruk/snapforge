package validation

import (
	"context"
	"errors"
	"fmt"
	"io/fs"
	"os"
	"path"
	"path/filepath"
	"slices"
	"strings"
)

var (
	errMissingDesktopRunner = errors.New("desktop validation runner is unavailable")
	errDesktopEntryLimit    = errors.New("more than 100 desktop entries require manual validation")
	errDuplicateDesktopKey  = errors.New("duplicate desktop entry key")
	errDesktopIconPath      = errors.New("icon path must start with ${SNAP}/ and have no redundant path components")
	errDesktopIconKey       = errors.New("snapd requires the literal Icon= key for an exported icon path")
)

// DesktopEntryValidator validates the actual desktop files in the built snap,
// including generated files absent from the repository checkout.
type DesktopEntryValidator struct{ Runner CommandRunner }

// ID identifies desktop-entry validation, separate from successful snap packing.
func (DesktopEntryValidator) ID() string { return "desktop-entry" }

// Preflight requires both extraction and desktop validation tools on the runner.
func (v DesktopEntryValidator) Preflight(ctx context.Context) error {
	return checkTools(ctx, v.Runner, "unsquashfs", "desktop-file-validate")
}

// Validate extracts only application desktop locations and validates regular files.
func (v DesktopEntryValidator) Validate(ctx context.Context, input Input) (Result, error) {
	result := Result{ValidatorID: v.ID(), Status: "failed"}
	if v.Runner == nil {
		result.Status = "unavailable"

		return result, errMissingDesktopRunner
	}

	mkdirAllErr := os.MkdirAll(input.OutputDir, 0o770)
	if mkdirAllErr != nil {
		return result, mkdirAllErr
	}

	directory, err := os.MkdirTemp(input.OutputDir, "desktop-check-")
	if err != nil {
		return result, err
	}

	chmodErr := os.Chmod(directory, 0o770|os.ModeSetgid)
	if chmodErr != nil {
		return result, chmodErr
	}
	// The worker must create the extraction root itself: unsquashfs restores
	// directory permissions and cannot chmod a directory owned by the API user.
	extracted := filepath.Join(directory, "rootfs")
	log := filepath.Join(input.OutputDir, "desktop-extract.log")
	extraction, err := runCommand(ctx, v.Runner, "unsquashfs (desktop files only)", Command{
		Name: "unsquashfs",
		Arguments: []string{
			"-no-progress", "-d", extracted,
			filepath.Join(input.OutputDir, "validation.snap"),
			"meta/gui/*.desktop", "usr/share/applications/*.desktop",
		},
		Directory: input.Workspace,
		LogPath:   log,
	})
	result.Commands = append(result.Commands, extraction)

	if err != nil || extraction.ExitCode != 0 {
		return result, commandFailure("desktop extraction", extraction.ExitCode, err)
	}

	files, err := prepareDesktopFiles(extracted, filepath.Join(directory, "lint"))
	if err != nil {
		return result, err
	}

	if len(files) == 0 && slices.Contains(input.RequiredValidators, v.ID()) {
		return result, &Failure{Reason: "no built desktop entry was available to verify the reported defect"}
	}

	if len(files) > 0 {
		log = filepath.Join(input.OutputDir, "desktop-validate.log")
		evidence, runErr := runCommand(ctx, v.Runner, "desktop-file-validate", Command{
			Name:      "desktop-file-validate",
			Arguments: files,
			Directory: input.Workspace,
			LogPath:   log,
		})
		result.Commands = append(result.Commands, evidence)

		if runErr != nil || evidence.ExitCode != 0 {
			return result, commandFailure("desktop-file-validate", evidence.ExitCode, runErr)
		}
	}

	result.Status = "passed"

	return result, nil
}

func prepareDesktopFiles(directory, lintDir string) ([]string, error) {
	root, err := os.OpenRoot(directory)
	if err != nil {
		return nil, err
	}

	defer func() { _ = root.Close() }() // The bounded reads determine validation results.

	files := []string{}

	err = fs.WalkDir(root.FS(), ".", func(path string, entry fs.DirEntry, err error) error {
		if err != nil {
			return err
		}

		if entry.IsDir() || !strings.HasSuffix(path, ".desktop") {
			return nil
		}

		if len(files) >= 100 {
			return errDesktopEntryLimit
		}

		file, err := desktopFileForLint(root, path, lintDir)
		if err != nil {
			return err
		}

		files = append(files, file)

		return nil
	})

	return files, err
}

func desktopFileForLint(root *os.Root, name, lintDir string) (string, error) {
	data, err := projectFile(root, name)
	if err != nil {
		return "", err
	}

	contents := string(data)
	if err := uniqueDesktopKeys(contents); err != nil {
		return "", &Failure{Reason: fmt.Sprintf("%s: %v", name, err)}
	}

	prepared, err := desktopIconsForLint(contents, path.Dir(name) == "meta/gui")
	if err != nil {
		return "", &Failure{Reason: fmt.Sprintf("%s: %v", name, err)}
	}

	if prepared == contents {
		return filepath.Join(root.Name(), name), nil
	}

	file := filepath.Join(lintDir, name)
	if err := os.MkdirAll(filepath.Dir(file), 0o750); err != nil {
		return "", err
	}

	return file, os.WriteFile(file, []byte(prepared), 0o640)
}

// snapd checks Icon paths before substituting the mount point in exported
// launchers. Snapcraft can also leave the same template in the source desktop
// file under usr/share/applications. The XDG linter only needs an absolute path.
func desktopIconsForLint(contents string, exported bool) (string, error) {
	lines := strings.Split(contents, "\n")
	for i, line := range lines {
		key, icon, _ := strings.Cut(strings.TrimSuffix(line, "\r"), "=")
		if !strings.Contains(icon, "/") {
			continue
		}

		trimmedKey := strings.TrimSpace(key)

		isIconKey := trimmedKey == "Icon" || strings.HasPrefix(trimmedKey, "Icon[") && strings.HasSuffix(trimmedKey, "]")
		if exported && key != "Icon" && isIconKey {
			return "", errDesktopIconKey
		}

		if key != "Icon" {
			continue
		}

		snapPath := strings.HasPrefix(icon, "${SNAP}/")
		switch {
		case snapPath && path.Clean(icon) == icon:
			lines[i] = strings.ReplaceAll(line, "${SNAP}", "/snap/validation/current")
		case exported || snapPath:
			return "", errDesktopIconPath
		}
	}

	return strings.Join(lines, "\n"), nil
}

func uniqueDesktopKeys(contents string) error {
	section := ""
	seen := map[string]bool{}

	for line := range strings.SplitSeq(contents, "\n") {
		line = strings.TrimSpace(line)
		if strings.HasPrefix(line, "[") && strings.HasSuffix(line, "]") {
			section = line

			continue
		}

		if line == "" || strings.HasPrefix(line, "#") {
			continue
		}

		key, _, found := strings.Cut(line, "=")
		if !found {
			continue
		}

		identity := section + "\x00" + strings.TrimSpace(key)
		if seen[identity] {
			return fmt.Errorf("%w %s in %s", errDuplicateDesktopKey, key, section)
		}

		seen[identity] = true
	}

	return nil
}
