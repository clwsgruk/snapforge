package runner

import (
	"context"
	"errors"
	"net/http"
	"os"
	"os/exec"
	"path/filepath"
	"slices"
	"strings"
)

var errValidationToolsUnavailable = errors.New("runner validation tools are unavailable")

var validationTools = []string{"snapcraft", "actionlint", "unsquashfs", "desktop-file-validate"}

// CheckTools verifies availability of named validation tools on the host runner.
// It neither executes repository code nor installs missing tools.
func (c *Client) CheckTools(ctx context.Context, names []string) error {
	var response struct {
		Ready bool `json:"ready"`
	}

	postErr := c.post(ctx, "/v1/check-tools", names, &response)
	if postErr != nil {
		return postErr
	}

	if !response.Ready {
		return errValidationToolsUnavailable
	}

	return nil
}

func (s *server) checkTools(writer http.ResponseWriter, request *http.Request) {
	var names []string
	if !decodeRequest(writer, request, &names) {
		return
	}

	for _, name := range names {
		if !slices.Contains(validationTools, name) {
			writeFailure(writer, http.StatusBadRequest, "unknown validation tool")

			return
		}

		_, lookPathErr := exec.LookPath(name)
		if lookPathErr != nil {
			writeFailure(writer, http.StatusUnprocessableEntity, "required runner tool is missing: "+name)

			return
		}
	}

	writeResult(writer, struct {
		Ready bool `json:"ready"`
	}{Ready: true})
}

func (s *server) validationCommandAllowed(command Command) bool {
	if !s.allowed(command.Directory) || !s.allowed(command.LogPath) {
		return false
	}

	lstatInfo, lstatErr := os.Lstat(command.LogPath)
	if lstatErr == nil && !lstatInfo.Mode().IsRegular() || lstatErr != nil && !os.IsNotExist(lstatErr) {
		return false
	}

	args := command.Arguments
	switch command.Name {
	case "snapcraft":
		return slices.Equal(args, []string{"test"}) || slices.Equal(args, []string{"clean", "--use-lxd"}) ||
			len(args) == 4 && slices.Equal(args[:3], []string{"pack", "--use-lxd", "--output"}) &&
				filepath.Base(args[3]) == args[3] && strings.HasPrefix(args[3], ".snapforge-validation-") && strings.HasSuffix(args[3], ".snap")
	case "actionlint":
		if len(args) < 4 || !slices.Equal(args[:3], []string{"-shellcheck=", "-pyflakes=", "-oneline"}) {
			return false
		}

		for _, arg := range args[3:] {
			relative, err := filepath.Rel(command.Directory, arg)
			if err != nil || filepath.Dir(relative) != ".github/workflows" || !s.validationPath(arg) {
				return false
			}
		}

		return true
	case "unsquashfs":
		return len(args) == 6 && args[0] == "-no-progress" && args[1] == "-d" &&
			s.validationExtractionPath(args[2]) && s.validationPath(args[3]) && filepath.Base(args[3]) == "validation.snap" &&
			args[4] == "meta/gui/*.desktop" && args[5] == "usr/share/applications/*.desktop"
	case "desktop-file-validate":
		if len(args) == 0 || len(args) > 100 {
			return false
		}

		for _, arg := range args {
			if !strings.HasSuffix(arg, ".desktop") || !s.validationPath(arg) {
				return false
			}
		}

		return true
	}

	return false
}

func (s *server) validationExtractionPath(path string) bool {
	if s.validationPath(path) {
		return true
	}
	// Permit the worker to create only a fresh root within an existing trusted
	// desktop-check reservation. Other validation paths must already exist.
	if !filepath.IsAbs(path) || !s.allowed(path) || filepath.Base(path) != "rootfs" {
		return false
	}

	_, lstatErr := os.Lstat(path)
	if !os.IsNotExist(lstatErr) {
		return false
	}

	parent := filepath.Dir(path)
	if !strings.HasPrefix(filepath.Base(parent), "desktop-check-") || !s.validationPath(parent) {
		return false
	}

	info, err := os.Lstat(parent)

	return err == nil && info.IsDir()
}

func (s *server) validationPath(path string) bool {
	if !filepath.IsAbs(path) || !s.allowed(path) {
		return false
	}

	resolved, err := filepath.EvalSymlinks(path)

	return err == nil && s.allowed(resolved)
}
