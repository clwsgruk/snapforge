package validation

import (
	"context"
	"errors"
	"os"
	"path/filepath"
	"slices"
	"strings"
	"testing"
	"time"

	"go.yaml.in/yaml/v3"
)

const guestSpreadFixture = `backends:
  craft:
    systems:
      - ubuntu-24.04
suites:
  spread/general/:
    summary: Isolated guest fixture
`

func writeGuestSpreadFixture(t *testing.T, config, task string) string {
	t.Helper()
	root := t.TempDir()

	project := filepath.Join(root, "spread", "general", "fixture")
	if err := os.MkdirAll(project, 0o700); err != nil {
		t.Fatalf("prepare isolated suite fixture: %v", err)
	}

	if err := os.WriteFile(filepath.Join(root, "snapcraft-test.yaml"), []byte(config), 0o600); err != nil {
		t.Fatalf("write Craft test configuration: %v", err)
	}

	if err := os.WriteFile(filepath.Join(project, "task.yaml"), []byte(task), 0o600); err != nil {
		t.Fatalf("write nested guest task: %v", err)
	}

	return root
}

func TestGuestSpreadHostPolicyStopsBeforeSnapcraft(t *testing.T) {
	for _, hostDirective := range []string{"repack", "reroot", "include", "allocate", "discard", "task-host-marker", "extension", "symlink"} {
		config, task := guestSpreadFixture, "summary: Guest fixture\nexecute: true\n"

		switch hostDirective {
		case "extension", "symlink":
		case "task-host-marker":
			task += "environment:\n  HOST_ONLY: '$(HOST:)'\n"
		default:
			config += hostDirective + ": ''\n"
		}

		workspace := writeGuestSpreadFixture(t, config, task)
		if hostDirective == "symlink" {
			if err := os.Symlink("spread.yaml", filepath.Join(workspace, "spread.yaml")); err != nil {
				t.Fatal(err)
			}
		}

		if hostDirective == "extension" {
			if err := os.WriteFile(filepath.Join(workspace, "spread", ".extension"), nil, 0o600); err != nil {
				t.Fatalf("write candidate extension marker: %v", err)
			}
		}

		runner := &packArtifactRunner{}

		result, err := (SnapBuildValidator{Runner: runner}).Validate(t.Context(), Input{
			Workspace: workspace, OutputDir: t.TempDir(), Architecture: "amd64",
		})
		if !IsUnavailable(err) || result.Status != "unavailable" || len(runner.commands) != 0 {
			t.Fatalf("host directive %q reached native commands: result=%+v err=%v", hostDirective, result, err)
		}
	}
}

type nestedSpreadFixtureRunner struct {
	packArtifactRunner
	projectYAML string
	artifact    string
	hyphenFile  string
	testExit    int
	testErr     error
}

func (*nestedSpreadFixtureRunner) CheckTools(context.Context, []string) error { return nil }

func (r *nestedSpreadFixtureRunner) Run(ctx context.Context, command Command) (int, time.Duration, error) {
	if command.Name != "craft.spread" {
		return r.packArtifactRunner.Run(ctx, command)
	}

	r.commands = append(r.commands, command)
	if r.testExit != 0 || r.testErr != nil {
		return r.testExit, time.Second, r.testErr
	}

	data, err := os.ReadFile(filepath.Join(command.Directory, "spread.yaml"))
	if err != nil {
		return 0, 0, err
	}

	r.projectYAML = string(data)

	data, err = os.ReadFile(filepath.Join(command.Directory, "workspace", guestSpreadArtifact))
	if err != nil {
		return 0, 0, err
	}

	r.artifact = string(data)

	data, err = os.ReadFile(filepath.Join(command.Directory, "workspace", "-release-notes"))
	if err != nil {
		return 0, 0, err
	}

	r.hyphenFile = string(data)

	return 0, time.Second, nil
}

func TestGuestSpreadRunsAuditedSuiteAgainstThePackedSnap(t *testing.T) {
	workspace := writeGuestSpreadFixture(t, guestSpreadFixture+"exclude: ['*.log']\n", "summary: Guest fixture\nexecute: |\n  true\n")
	if err := os.WriteFile(filepath.Join(workspace, "-release-notes"), []byte("fixture"), 0o600); err != nil {
		t.Fatalf("write ordinary hyphen-prefixed file: %v", err)
	}

	runner := &nestedSpreadFixtureRunner{packArtifactRunner: packArtifactRunner{produceSnap: true}}

	result, err := (SnapBuildValidator{Runner: runner}).Validate(t.Context(), Input{
		Workspace: workspace, OutputDir: t.TempDir(), Architecture: "amd64",
	})
	if err != nil || result.Status != "passed" || runner.artifact != "snap" ||
		!strings.Contains(runner.projectYAML, "type: lxd") || !strings.Contains(runner.projectYAML, "spread/general/") ||
		!strings.Contains(runner.projectYAML, "ubuntu-24.04:") || !strings.Contains(runner.projectYAML, "image: ubuntu:24.04") {
		t.Fatalf("nested Spread did not test the exact built artifact: result=%+v err=%v yaml=%q", result, err, runner.projectYAML)
	}

	var archive struct {
		Include []string `yaml:"include"`
		Exclude []string `yaml:"exclude"`
	}
	if err := yaml.Unmarshal([]byte(runner.projectYAML), &archive); err != nil || len(archive.Include) != 1 || archive.Include[0] != "." ||
		len(archive.Exclude) != 1 || archive.Exclude[0] != "*.log" || runner.hyphenFile != "fixture" {
		t.Fatalf("nested archive did not retain files as data with a fixed operand and compatible excludes: %+v, %v", archive, err)
	}
}

func TestGuestSpreadRefusesExcludesThatRemoveThePackedSnap(t *testing.T) {
	for _, pattern := range []string{"*.snap", guestSpreadArtifact, "./" + guestSpreadArtifact, "*"} {
		workspace := writeGuestSpreadFixture(t, guestSpreadFixture+"exclude: ['"+pattern+"']\n", "summary: Guest fixture\nexecute: true\n")
		runner := &packArtifactRunner{}

		result, err := (SnapBuildValidator{Runner: runner}).Validate(t.Context(), Input{
			Workspace: workspace, OutputDir: t.TempDir(), Architecture: "amd64",
		})
		if !IsUnavailable(err) || !strings.Contains(result.Diagnostic, "removes the validated snap") || len(runner.commands) != 0 {
			t.Fatalf("exclude pattern %q did not refuse native execution: result=%+v err=%v", pattern, result, err)
		}
	}
}

func TestSpreadFailureAlwaysCleansUp(t *testing.T) {
	for _, tc := range []struct {
		name string
		exit int
		err  error
	}{
		{"spread.yaml", 2, nil},
		{"snapcraft-test.yaml", 0, errWorkerUnavailable},
	} {
		t.Run(tc.name, func(t *testing.T) {
			workspace := writeGuestSpreadFixture(t, guestSpreadFixture, "summary: Guest fixture\nexecute: true\n")
			if err := os.Rename(filepath.Join(workspace, "snapcraft-test.yaml"), filepath.Join(workspace, tc.name)); err != nil {
				t.Fatal(err)
			}

			runner := &nestedSpreadFixtureRunner{packArtifactRunner: packArtifactRunner{produceSnap: true}, testExit: tc.exit, testErr: tc.err}

			result, err := (SnapBuildValidator{Runner: runner}).Validate(t.Context(), Input{Workspace: workspace, OutputDir: t.TempDir(), Architecture: "amd64"})
			if result.Status != "failed" || IsRejected(err) != (tc.exit != 0) || tc.err != nil && !errors.Is(err, tc.err) {
				t.Fatalf("Spread result=%+v err=%v", result, err)
			}

			commands := runner.commands
			if len(commands) != 3 || commands[1].Name != "craft.spread" || !slices.Equal(commands[1].Arguments, []string{"craft:"}) || !slices.Equal(commands[2].Arguments, []string{"clean", "--use-lxd"}) {
				t.Fatalf("commands=%+v", commands)
			}

			if _, err := os.Stat(commands[1].Directory); !errors.Is(err, os.ErrNotExist) {
				t.Fatalf("private suite was not removed: %v", err)
			}
		})
	}
}
