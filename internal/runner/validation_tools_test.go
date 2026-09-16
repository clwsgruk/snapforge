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
		if err := os.MkdirAll(directory, 0o770); err != nil {
			t.Fatalf("create validation directory: %v", err)
		}
	}
	workflow, snap, desktop := filepath.Join(workspace, ".github/workflows/build.yml"), filepath.Join(output, "validation.snap"), filepath.Join(output, "app.desktop")
	for _, path := range []string{workflow, snap, desktop} {
		if err := os.WriteFile(path, []byte("fixture"), 0o640); err != nil {
			t.Fatalf("write validation fixture: %v", err)
		}
	}
	handler := &server{root: root}
	extraction := filepath.Join(output, "desktop-check-test")
	if err := os.Mkdir(extraction, 0o770); err != nil {
		t.Fatalf("create desktop extraction reservation: %v", err)
	}
	for _, test := range []struct {
		name      string
		arguments []string
		allowed   bool
	}{
		{"actionlint", []string{"-shellcheck=", "-pyflakes=", "-oneline", workflow}, true},
		{"actionlint", []string{"-shellcheck=/bin/sh", "-pyflakes=", "-oneline", workflow}, false},
		{"actionlint", []string{"-shellcheck=", "-pyflakes=", "-oneline", "/etc/passwd"}, false},
		{"unsquashfs", []string{"-no-progress", "-d", output, snap, "meta/gui/*.desktop", "usr/share/applications/*.desktop"}, true},
		{"unsquashfs", []string{"-no-progress", "-d", filepath.Join(extraction, "rootfs"), snap, "meta/gui/*.desktop", "usr/share/applications/*.desktop"}, true},
		{"unsquashfs", []string{"-no-progress", "-d", filepath.Join(extraction, "arbitrary"), snap, "meta/gui/*.desktop", "usr/share/applications/*.desktop"}, false},
		{"unsquashfs", []string{"-no-progress", "-d", filepath.Join(output, "missing", "rootfs"), snap, "meta/gui/*.desktop", "usr/share/applications/*.desktop"}, false},
		{"unsquashfs", []string{"-no-progress", "-d", "/etc", snap, "meta/gui/*.desktop", "usr/share/applications/*.desktop"}, false},
		{"unsquashfs", []string{"-no-progress", "-d", output, snap, "*", "*"}, false},
		{"desktop-file-validate", []string{desktop}, true},
		{"desktop-file-validate", []string{"--help"}, false},
		{"bash", []string{"-c", "true"}, false},
	} {
		command := Command{Name: test.name, Arguments: test.arguments, Directory: workspace, LogPath: filepath.Join(output, "check.log")}
		if actual := handler.validationCommandAllowed(command); actual != test.allowed {
			t.Fatalf("command=%+v allowed=%t want=%t", command, actual, test.allowed)
		}
	}
	escape := filepath.Join(output, "escape.desktop")
	if err := os.Symlink("/etc/passwd", escape); err != nil {
		t.Fatalf("create escaping validation symlink: %v", err)
	}
	if handler.validationPath(escape) {
		t.Fatal("validation allowed symlink outside runner root")
	}
	if err := os.Symlink("/etc", filepath.Join(extraction, "rootfs")); err != nil {
		t.Fatalf("create escaping extraction symlink: %v", err)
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
		t.Fatalf("status=%d body=%s", response.Code, response.Body.String())
	}
}
