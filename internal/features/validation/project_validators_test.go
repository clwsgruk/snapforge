package validation

import (
	"context"
	"errors"
	"os"
	"path/filepath"
	"strings"
	"testing"
	"time"
)

var (
	errWorkerExtractionRequired = errors.New("extraction root must be created by the worker")
	errMissingActionlint        = errors.New("actionlint missing on host")
)

type projectRunner struct {
	commands    []Command
	toolError   error
	exit        int
	failCommand string
	desktop     string
}

func (r *projectRunner) CheckTools(context.Context, []string) error { return r.toolError }

func (r *projectRunner) Run(_ context.Context, command Command) (int, time.Duration, error) {
	r.commands = append(r.commands, command)
	if command.Name == "unsquashfs" {
		// A host worker cannot restore snap permissions on an API-owned root.
		_, lstatErr := os.Lstat(command.Arguments[2])
		if !errors.Is(lstatErr, os.ErrNotExist) {
			return 1, 0, errWorkerExtractionRequired
		}

		mkdirErr := os.Mkdir(command.Arguments[2], 0o770)
		if mkdirErr != nil {
			return 1, 0, mkdirErr
		}
	}

	if command.Name == "unsquashfs" && r.desktop != "" {
		path := filepath.Join(command.Arguments[2], "meta/gui/example.desktop")

		mkdirAllErr := os.MkdirAll(filepath.Dir(path), 0o770)
		if mkdirAllErr != nil {
			return 1, 0, mkdirAllErr
		}

		writeFileErr := os.WriteFile(path, []byte(r.desktop), 0o640)
		if writeFileErr != nil {
			return 1, 0, writeFileErr
		}
	}

	if command.Name == r.failCommand {
		return r.exit, time.Millisecond, nil
	}

	return 0, time.Millisecond, nil
}

func writeProject(t *testing.T, root, name, contents string) {
	t.Helper()

	path := filepath.Join(root, name)

	mkdirAllErr := os.MkdirAll(filepath.Dir(path), 0o770)
	if mkdirAllErr != nil {
		t.Fatalf("create project fixture directory for %s: %v", name, mkdirAllErr)
	}

	writeFileErr := os.WriteFile(path, []byte(contents), 0o640)
	if writeFileErr != nil {
		t.Fatalf("write project fixture %s: %v", name, writeFileErr)
	}
}

func TestWorkflowValidationDoesNotAcceptNativeBuildOrDeletedWorkflow(t *testing.T) {
	for _, test := range []struct {
		name, workflow string
		exit           int
		passed         bool
	}{
		{name: "retired", workflow: "on: push\njobs:\n  build:\n    runs-on: ubuntu-latest\n    steps:\n      - uses: actions/upload-artifact@v3\n"},
		{name: "missing"},
		{name: "malformed", workflow: "jobs: ["},
		{name: "linter-failure", workflow: "on: push\njobs: {}\n", exit: 1},
		{name: "updated", workflow: "on: push\njobs:\n  build:\n    runs-on: ubuntu-latest\n    steps:\n      - uses: actions/upload-artifact@v4\n", passed: true},
	} {
		t.Run(test.name, func(t *testing.T) {
			root, output := t.TempDir(), t.TempDir()
			if test.workflow != "" {
				writeProject(t, root, ".github/workflows/build.yml", test.workflow)
			}

			runner := &projectRunner{exit: test.exit, failCommand: "actionlint"}

			result, err := (WorkflowValidator{Runner: runner}).Validate(t.Context(), Input{Workspace: root, OutputDir: output, WorkflowPath: ".github/workflows/build.yml", RequiredValidators: []string{"github-workflow"}})
			if (err == nil) != test.passed || (result.Status == "passed") != test.passed {
				t.Fatalf("result=%+v err=%v", result, err)
			}

			if test.passed && (len(runner.commands) != 1 || runner.commands[0].Name != "actionlint") {
				t.Fatalf("commands=%v", runner.commands)
			}
		})
	}
}

func TestArchitectureValidationChecksActualConflict(t *testing.T) {
	for _, test := range []struct {
		name, project, step string
		passed              bool
	}{
		{"conflicting-argument", "architectures: [amd64]\n", "run: snapcraft pack --build-on amd64", false},
		{"conflicting-input", "architectures: [amd64]\n", "uses: snapcrafters/ci/release@main\n        with:\n          build-on: amd64", false},
		{"opaque-external-command", "architectures: [amd64]\n", "uses: snapcrafters/ci/release@main", false},
		{"removed-project-list", "name: example\n", "run: snapcraft pack --build-on amd64", true},
		{"removed-command-flag", "architectures: [amd64]\n", "run: snapcraft pack", true},
	} {
		t.Run(test.name, func(t *testing.T) {
			root := t.TempDir()
			writeProject(t, root, "snapcraft.yaml", test.project)
			writeProject(t, root, ".github/workflows/build.yml", "on: push\njobs:\n  build:\n    runs-on: ubuntu-latest\n    steps:\n      - "+test.step+"\n")

			result, err := (ArchitectureValidator{}).Validate(t.Context(), Input{Workspace: root, RequiredValidators: []string{"snapcraft-architecture"}})
			if (err == nil) != test.passed || (result.Status == "passed") != test.passed {
				t.Fatalf("result=%+v err=%v", result, err)
			}
		})
	}
}

func TestDesktopValidationChecksBuiltFilesAndRejectsMissingEvidence(t *testing.T) {
	valid := "[Desktop Entry]\nType=Application\nName=Example\nExec=example\nMimeType=x-scheme-handler/example;\n"
	for _, test := range []struct {
		name, desktop string
		exit          int
		passed        bool
	}{
		{"valid", valid, 0, true}, {"duplicate", valid + "MimeType=text/plain;\n", 0, false}, {"no-file", "", 0, false}, {"validator-failure", valid, 1, false},
	} {
		t.Run(test.name, func(t *testing.T) {
			runner := &projectRunner{desktop: test.desktop, exit: test.exit, failCommand: "desktop-file-validate"}

			result, err := (DesktopEntryValidator{Runner: runner}).Validate(t.Context(), Input{Workspace: t.TempDir(), OutputDir: t.TempDir(), RequiredValidators: []string{"desktop-entry"}})
			if (err == nil) != test.passed || (result.Status == "passed") != test.passed {
				t.Fatalf("result=%+v err=%v", result, err)
			}

			if test.passed && (len(runner.commands) != 2 || runner.commands[1].Name != "desktop-file-validate") {
				t.Fatalf("commands=%v", runner.commands)
			}
		})
	}
}

func TestProjectValidationRejectsEscapingSymlink(t *testing.T) {
	root, outside := t.TempDir(), t.TempDir()
	writeProject(t, outside, "private.yml", "on: push\njobs: {}\n")

	mkdirAllErr := os.MkdirAll(filepath.Join(root, ".github/workflows"), 0o770)
	if mkdirAllErr != nil {
		t.Fatalf("create workflow directory: %v", mkdirAllErr)
	}

	symlinkErr := os.Symlink(filepath.Join(outside, "private.yml"), filepath.Join(root, ".github/workflows/build.yml"))
	if symlinkErr != nil {
		t.Fatalf("create escaping workflow symlink: %v", symlinkErr)
	}

	runner := &projectRunner{}

	_, err := (WorkflowValidator{Runner: runner}).Validate(t.Context(), Input{Workspace: root, OutputDir: t.TempDir()})
	if err == nil || len(runner.commands) != 0 {
		t.Fatalf("escaping symlink reached command: err=%v commands=%v", err, runner.commands)
	}
}

func TestPreflightRequiresSpecificValidationAndHostTools(t *testing.T) {
	native, err := New(SnapBuildValidator{Runner: &projectRunner{}})
	if err != nil {
		t.Fatalf("create native validator registry: %v", err)
	}

	if native.Supports([]string{"github-workflow"}) || native.Preflight(t.Context(), []string{"desktop-entry"}) == nil {
		t.Fatal("native packing satisfied unrelated validation")
	}

	runner := &projectRunner{toolError: errMissingActionlint}

	registry, err := New(WorkflowValidator{Runner: runner})
	if err != nil {
		t.Fatalf("create workflow validator registry: %v", err)
	}

	preflightErr := registry.Preflight(t.Context(), []string{"github-workflow"})
	if preflightErr == nil || !strings.Contains(preflightErr.Error(), "actionlint") {
		t.Fatalf("preflight=%v", preflightErr)
	}

	runner.toolError = nil

	preflightErr2 := registry.Preflight(t.Context(), []string{"github-workflow"})
	if preflightErr2 != nil {
		t.Fatalf("preflight configured workflow validator: %v", preflightErr2)
	}

	if len(runner.commands) != 0 {
		t.Fatal("preflight executed repository commands")
	}
}
