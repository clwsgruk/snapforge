package validation

import (
	"os"
	"path/filepath"
	"testing"
)

func TestSnapProjectFollowsFailedWorkflow(t *testing.T) {
	for _, test := range []struct {
		name, value, second string
		valid               bool
	}{
		{name: "sdk", value: "sdk", valid: true},
		{name: "default", value: "", valid: true},
		{name: "root", value: ".", valid: true},
		{name: "expression", value: "${{ matrix.project }}"},
		{name: "escape", value: "../outside"},
		{name: "absolute", value: "/tmp/project"},
		{name: "ambiguous", value: "sdk", second: "content"},
		{name: "missing", value: "missing"},
		{name: "symlink", value: "linked"},
	} {
		t.Run(test.name, func(t *testing.T) {
			workspace := t.TempDir()
			for _, name := range []string{"sdk", "content"} {
				mkdirErr := os.Mkdir(filepath.Join(workspace, name), 0o770)
				if mkdirErr != nil {
					t.Fatalf("create selected project fixture: %v", mkdirErr)
				}
			}

			symlinkErr := os.Symlink(filepath.Join(workspace, "sdk"), filepath.Join(workspace, "linked"))
			if symlinkErr != nil {
				t.Fatalf("create project symlink fixture: %v", symlinkErr)
			}

			workflow := "on: push\njobs:\n  release:\n    steps:\n      - uses: snapcrafters/ci/release-to-candidate@main\n"
			if test.value != "" {
				workflow += "        with:\n          snapcraft-project-root: '" + test.value + "'\n"
			}

			if test.second != "" {
				workflow += "      - uses: snapcrafters/ci/call-for-testing@main\n        with:\n          snapcraft-project-root: '" + test.second + "'\n"
			}

			writeProject(t, workspace, ".github/workflows/sdk.yml", workflow)

			directory, err := snapProjectDirectory(Input{Workspace: workspace, WorkflowPath: ".github/workflows/sdk.yml"})
			if (err == nil) != test.valid {
				t.Fatalf("project=%s error=%v", directory, err)
			}

			if test.valid {
				want := workspace
				if test.value != "" {
					want = filepath.Join(workspace, test.value)
				}

				if directory != want {
					t.Fatalf("project=%s want=%s", directory, want)
				}
			}
		})
	}
}

func TestSnapBuildRunsInSelectedProject(t *testing.T) {
	workspace, output := t.TempDir(), t.TempDir()

	mkdirErr := os.Mkdir(filepath.Join(workspace, "sdk"), 0o770)
	if mkdirErr != nil {
		t.Fatalf("create SDK project fixture: %v", mkdirErr)
	}

	writeProject(t, workspace, ".github/workflows/sdk.yml", "on: push\njobs:\n  release:\n    steps:\n      - uses: snapcrafters/ci/release-to-candidate@main\n        with:\n          snapcraft-project-root: sdk\n")

	runner := successfulPack()

	result, err := (SnapBuildValidator{Runner: runner}).Validate(t.Context(), Input{Workspace: workspace, OutputDir: output, WorkflowPath: ".github/workflows/sdk.yml"})
	if err != nil || result.Status != "passed" {
		t.Fatalf("result=%+v error=%v", result, err)
	}

	if len(runner.commands) != 2 || runner.commands[0].Directory != filepath.Join(workspace, "sdk") || runner.commands[1].Directory != runner.commands[0].Directory {
		t.Fatalf("unexpected build and cleanup for selected SDK project: %+v", runner.commands)
	}

	contents, err := os.ReadFile(filepath.Join(output, "validation.snap"))
	if err != nil || string(contents) != "snap" {
		t.Fatalf("snap=%s error=%v", contents, err)
	}
}
