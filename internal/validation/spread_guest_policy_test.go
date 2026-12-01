package validation

import (
	"context"
	"os"
	"path/filepath"
	"strings"
	"testing"
	"time"

	"go.yaml.in/yaml/v3"
	"hegel.dev/go/hegel"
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
	hegel.Test(t, func(ht *hegel.T) {
		config, task := guestSpreadFixture, "summary: Guest fixture\nexecute: true\n"

		hostDirective := hegel.Draw(ht, hegel.SampledFrom([]string{"repack", "reroot", "include", "allocate", "discard", "task-host-marker", "extension"}))
		switch hostDirective {
		case "extension":
		case "task-host-marker":
			task += "environment:\n  HOST_ONLY: '$(HOST:)'\n"
		default:
			config += hostDirective + ": ''\n"
		}

		workspace := writeGuestSpreadFixture(t, config, task)
		if hostDirective == "extension" {
			if err := os.WriteFile(filepath.Join(workspace, "spread", ".extension"), nil, 0o600); err != nil {
				ht.Fatalf("write candidate extension marker: %v", err)
			}
		}

		runner := &spreadDiscoveryRunner{}

		result, err := (SnapBuildValidator{Runner: runner, RequireGuestSpread: true}).Validate(t.Context(), Input{
			Workspace: workspace, OutputDir: t.TempDir(), Architecture: "amd64",
		})
		if !IsUnavailable(err) || result.Status != "unavailable" || len(runner.commands) != 0 {
			ht.Fatalf("host directive %q reached native commands: result=%+v err=%v", hostDirective, result, err)
		}
	}, hegel.WithTestCases(30))
}

type nestedSpreadFixtureRunner struct {
	spreadDiscoveryRunner
	projectYAML string
	artifact    string
	hyphenFile  string
}

func (*nestedSpreadFixtureRunner) CheckTools(context.Context, []string) error { return nil }

func (r *nestedSpreadFixtureRunner) Run(ctx context.Context, command Command) (int, time.Duration, error) {
	if command.Name != "craft.spread" {
		return r.spreadDiscoveryRunner.Run(ctx, command)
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

	runner := &nestedSpreadFixtureRunner{}

	result, err := (SnapBuildValidator{Runner: runner, RequireGuestSpread: true}).Validate(t.Context(), Input{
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
	hegel.Test(t, func(ht *hegel.T) {
		pattern := hegel.Draw(ht, hegel.SampledFrom([]string{"*.snap", guestSpreadArtifact, "./" + guestSpreadArtifact, "*"}))
		workspace := writeGuestSpreadFixture(t, guestSpreadFixture+"exclude: ['"+pattern+"']\n", "summary: Guest fixture\nexecute: true\n")
		runner := &spreadDiscoveryRunner{}

		result, err := (SnapBuildValidator{Runner: runner, RequireGuestSpread: true}).Validate(t.Context(), Input{
			Workspace: workspace, OutputDir: t.TempDir(), Architecture: "amd64",
		})
		if !IsUnavailable(err) || !strings.Contains(result.Diagnostic, "removes the validated snap") || len(runner.commands) != 0 {
			ht.Fatalf("exclude pattern %q did not refuse native execution: result=%+v err=%v", pattern, result, err)
		}
	}, hegel.WithTestCases(20))
}
