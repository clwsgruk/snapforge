package validation

import (
	"context"
	"errors"
	"os"
	"os/exec"
	"path/filepath"
	"testing"
	"time"
)

type executableRunner struct{}

func (executableRunner) Run(ctx context.Context, input Command) (int, time.Duration, error) {
	command := exec.CommandContext(ctx, input.Name, input.Arguments...)
	command.Dir = input.Directory
	output, err := command.CombinedOutput()

	writeFileWriteErr := os.WriteFile(input.LogPath, output, 0o640)
	if writeFileWriteErr != nil {
		return 1, 0, writeFileWriteErr
	}

	if exit, ok := errors.AsType[*exec.ExitError](err); ok {
		return exit.ExitCode(), 0, nil
	}

	return 0, 0, err
}

func requireTool(t *testing.T, name string) {
	t.Helper()

	_, lookPathErr := exec.LookPath(name)
	if lookPathErr != nil {
		t.Skipf("optional real-tool integration: %s unavailable", name)
	}
}

func TestWorkflowRealActionlint(t *testing.T) {
	requireTool(t, "actionlint")

	for _, test := range []struct {
		name, run string
		passed    bool
	}{
		{"valid", "echo hello", true}, {"invalid-expression", "echo '${{ nonexistent.context }}'", false},
	} {
		t.Run(test.name, func(t *testing.T) {
			workspace, output := t.TempDir(), t.TempDir()
			writeProject(t, workspace, ".github/workflows/build.yml", "name: Build\non: push\njobs:\n  build:\n    runs-on: ubuntu-latest\n    steps:\n      - run: "+test.run+"\n")

			result, err := (WorkflowValidator{Runner: executableRunner{}}).Validate(t.Context(), Input{Workspace: workspace, OutputDir: output, RequiredValidators: []string{"github-workflow"}})
			if (err == nil) != test.passed {
				t.Fatalf("result=%+v err=%v", result, err)
			}
		})
	}
}

func TestDesktopRealBuiltSnap(t *testing.T) {
	for _, name := range []string{"mksquashfs", "unsquashfs", "desktop-file-validate"} {
		requireTool(t, name)
	}

	source, output := t.TempDir(), t.TempDir()
	writeProject(t, source, "meta/snap.yaml", "name: example\nversion: '1'\n")
	writeProject(t, source, "meta/gui/example.desktop", "[Desktop Entry]\nType=Application\nName=Example\nExec=example\nMimeType=text/plain;\n")

	command := exec.CommandContext(t.Context(), "mksquashfs", source, filepath.Join(output, "validation.snap"), "-noappend", "-processors", "1", "-no-progress")
	if data, err := command.CombinedOutput(); err != nil {
		t.Fatalf("build fixture snap: %v: %s", err, data)
	}

	result, err := (DesktopEntryValidator{Runner: executableRunner{}}).Validate(t.Context(), Input{
		Workspace: t.TempDir(), OutputDir: output, RequiredValidators: []string{"desktop-entry"},
	})
	if err != nil || result.Status != "passed" {
		t.Fatalf("validate packaged desktop entry: result=%+v error=%v", result, err)
	}
}
