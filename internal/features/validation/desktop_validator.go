package validation

import (
	"context"
	"errors"
	"fmt"
	"io/fs"
	"os"
	"path/filepath"
	"slices"
	"strings"
)

var (
	errMissingDesktopRunner = errors.New("desktop validation runner is unavailable")
	errDesktopEntryLimit    = errors.New("more than 100 desktop entries require manual validation")
	errDuplicateDesktopKey  = errors.New("duplicate desktop entry key")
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
	directory = filepath.Join(directory, "rootfs")
	log := filepath.Join(input.OutputDir, "desktop-extract.log")
	exit, duration, err := v.Runner.Run(ctx, Command{Name: "unsquashfs", Arguments: []string{"-no-progress", "-d", directory, filepath.Join(input.OutputDir, "validation.snap"), "meta/gui/*.desktop", "usr/share/applications/*.desktop"}, Directory: input.Workspace, LogPath: log})

	result.Commands = append(result.Commands, CommandResult{Name: "unsquashfs (desktop files only)", ExitCode: exit, DurationMS: duration.Milliseconds(), LogPath: log})
	if err != nil || exit != 0 {
		return result, commandFailure("desktop extraction", exit, err)
	}

	root, err := os.OpenRoot(directory)
	if err != nil {
		return result, err
	}

	defer func() { _ = root.Close() }() // The bounded reads determine validation results.

	files := []string{}

	err = fs.WalkDir(root.FS(), ".", func(path string, entry fs.DirEntry, err error) error {
		if err != nil {
			return err
		}

		if entry.IsDir() {
			return nil
		}

		if !strings.HasSuffix(path, ".desktop") {
			return nil
		}

		if len(files) >= 100 {
			return errDesktopEntryLimit
		}

		data, err := projectFile(root, path)
		if err != nil {
			return err
		}

		uniqueDesktopKeysErr := uniqueDesktopKeys(string(data))
		if uniqueDesktopKeysErr != nil {
			return &Failure{Reason: fmt.Sprintf("%s: %v", path, uniqueDesktopKeysErr)}
		}

		files = append(files, filepath.Join(directory, path))

		return nil
	})
	if err != nil {
		return result, err
	}

	if len(files) == 0 && slices.Contains(input.RequiredValidators, v.ID()) {
		return result, &Failure{Reason: "no built desktop entry was available to verify the reported defect"}
	}

	if len(files) > 0 {
		log = filepath.Join(input.OutputDir, "desktop-validate.log")
		exit, duration, err = v.Runner.Run(ctx, Command{Name: "desktop-file-validate", Arguments: files, Directory: input.Workspace, LogPath: log})

		result.Commands = append(result.Commands, CommandResult{Name: "desktop-file-validate", ExitCode: exit, DurationMS: duration.Milliseconds(), LogPath: log})
		if err != nil || exit != 0 {
			return result, commandFailure("desktop-file-validate", exit, err)
		}
	}

	result.Status = "passed"

	return result, nil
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
