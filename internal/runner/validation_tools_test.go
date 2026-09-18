package runner

import (
	"bytes"
	"net/http"
	"net/http/httptest"
	"os"
	"path/filepath"
	"testing"
)

func TestValidationCommandAllowlistRejectsArbitraryFlagsAndPaths(t *testing.T) {
	root := t.TempDir()

	workspace, output := filepath.Join(root, "workspace"), filepath.Join(root, "output")
	for _, directory := range []string{filepath.Join(workspace, ".github/workflows"), output} {
		mkdirAllErr := os.MkdirAll(directory, 0o770)
		if mkdirAllErr != nil {
			t.Fatalf("create validation directory: %v", mkdirAllErr)
		}
	}

	workflow, snap, desktop := filepath.Join(workspace, ".github/workflows/build.yml"), filepath.Join(output, "validation.snap"), filepath.Join(output, "app.desktop")
	for _, path := range []string{workflow, snap, desktop} {
		writeFileErr := os.WriteFile(path, []byte("fixture"), 0o640)
		if writeFileErr != nil {
			t.Fatalf("write validation fixture: %v", writeFileErr)
		}
	}

	handler := &server{root: root}
	extraction := filepath.Join(output, "desktop-check-test")

	mkdirErr := os.Mkdir(extraction, 0o770)
	if mkdirErr != nil {
		t.Fatalf("create desktop extraction reservation: %v", mkdirErr)
	}

	for _, test := range []struct {
		name      string
		command   string
		arguments []string
		allowed   bool
	}{
		{name: "safe actionlint flags", command: "actionlint", arguments: []string{"-shellcheck=", "-pyflakes=", "-oneline", workflow}, allowed: true},
		{
			name:      "shellcheck executable override",
			command:   "actionlint",
			arguments: []string{"-shellcheck=/bin/sh", "-pyflakes=", "-oneline", workflow},
			allowed:   false,
		},
		{
			name:      "workflow outside root",
			command:   "actionlint",
			arguments: []string{"-shellcheck=", "-pyflakes=", "-oneline", "/etc/passwd"},
			allowed:   false,
		},
		{
			name:      "extract directly into output",
			command:   "unsquashfs",
			arguments: []string{"-no-progress", "-d", output, snap, "meta/gui/*.desktop", "usr/share/applications/*.desktop"},
			allowed:   true,
		},
		{
			name:      "reserved rootfs extraction",
			command:   "unsquashfs",
			arguments: []string{"-no-progress", "-d", filepath.Join(extraction, "rootfs"), snap, "meta/gui/*.desktop", "usr/share/applications/*.desktop"},
			allowed:   true,
		},
		{
			name:      "arbitrary extraction child",
			command:   "unsquashfs",
			arguments: []string{"-no-progress", "-d", filepath.Join(extraction, "arbitrary"), snap, "meta/gui/*.desktop", "usr/share/applications/*.desktop"},
			allowed:   false,
		},
		{
			name:      "missing extraction reservation",
			command:   "unsquashfs",
			arguments: []string{"-no-progress", "-d", filepath.Join(output, "missing", "rootfs"), snap, "meta/gui/*.desktop", "usr/share/applications/*.desktop"},
			allowed:   false,
		},
		{
			name:      "extraction outside root",
			command:   "unsquashfs",
			arguments: []string{"-no-progress", "-d", "/etc", snap, "meta/gui/*.desktop", "usr/share/applications/*.desktop"},
			allowed:   false,
		},
		{name: "wildcard extraction expansion", command: "unsquashfs", arguments: []string{"-no-progress", "-d", output, snap, "*", "*"}, allowed: false},
		{name: "desktop file inside output", command: "desktop-file-validate", arguments: []string{desktop}, allowed: true},
		{name: "desktop validator arbitrary flag", command: "desktop-file-validate", arguments: []string{"--help"}, allowed: false},
		{name: "arbitrary shell command", command: "bash", arguments: []string{"-c", "true"}, allowed: false},
	} {
		t.Run(test.name, func(t *testing.T) {
			command := Command{Name: test.command, Arguments: test.arguments, Directory: workspace, LogPath: filepath.Join(output, "check.log")}
			if actual := handler.validationCommandAllowed(command); actual != test.allowed {
				t.Errorf("validationCommandAllowed(%+v) = %v, want %v", command, actual, test.allowed)
			}
		})
	}

	escape := filepath.Join(output, "escape.desktop")

	symlinkErr := os.Symlink("/etc/passwd", escape)
	if symlinkErr != nil {
		t.Fatalf("create escaping validation symlink: %v", symlinkErr)
	}

	if handler.validationPath(escape) {
		t.Fatal("validation allowed symlink outside runner root")
	}

	symlinkErr2 := os.Symlink("/etc", filepath.Join(extraction, "rootfs"))
	if symlinkErr2 != nil {
		t.Fatalf("create escaping extraction symlink: %v", symlinkErr2)
	}

	if handler.validationExtractionPath(filepath.Join(extraction, "rootfs")) {
		t.Fatal("extraction allowed symlink outside runner root")
	}
}

func TestToolPreflightRejectsUnknownToolWithoutExecutingIt(t *testing.T) {
	handler := &server{}
	request := httptest.NewRequest(http.MethodPost, "/v1/check-tools", bytes.NewBufferString(`["/bin/sh"]`))
	response := httptest.NewRecorder()
	handler.checkTools(response, request)

	if response.Code != http.StatusBadRequest {
		t.Errorf("status = %d, want %d; body=%s", response.Code, http.StatusBadRequest, response.Body.String())
	}

	if response.Body.String() != "{\"error\":\"unknown validation tool\"}\n" {
		t.Errorf("response = %q, want unknown validation tool error", response.Body.String())
	}
}
