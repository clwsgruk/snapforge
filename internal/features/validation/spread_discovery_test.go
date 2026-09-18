package validation

import (
	"context"
	"errors"
	"os"
	"path/filepath"
	"slices"
	"syscall"
	"testing"
	"time"
)

type spreadDiscoveryRunner struct {
	commands []Command
}

func (r *spreadDiscoveryRunner) Run(_ context.Context, command Command) (int, time.Duration, error) {
	r.commands = append(r.commands, command)
	if len(command.Arguments) > 0 && command.Arguments[0] == "pack" {
		err := os.WriteFile(filepath.Join(command.Directory, command.Arguments[len(command.Arguments)-1]), []byte("snap"), 0o640)
		if err != nil {
			return 0, 0, err
		}
	}

	return 0, time.Second, nil
}

func TestSnapBuildSpreadDiscovery(t *testing.T) {
	tests := []struct {
		name          string
		spreadFile    bool
		spreadLoop    bool
		wantStatus    string
		wantArguments [][]string
		wantError     error
	}{
		{
			name:          "absent Spread builds only",
			wantStatus:    "passed",
			wantArguments: [][]string{{"pack", "--use-lxd"}},
		},
		{
			name:          "declared Spread builds then tests",
			spreadFile:    true,
			wantStatus:    "passed",
			wantArguments: [][]string{{"pack", "--use-lxd"}, {"test"}},
		},
		{
			name:          "discovery error cannot silently pass",
			spreadLoop:    true,
			wantStatus:    "unavailable",
			wantArguments: [][]string{{"pack", "--use-lxd"}},
			wantError:     syscall.ELOOP,
		},
	}
	for _, tc := range tests {
		t.Run(tc.name, func(t *testing.T) {
			workspace := t.TempDir()
			if tc.spreadFile {
				err := os.WriteFile(filepath.Join(workspace, "spread.yaml"), []byte("project: test\n"), 0o640)
				if err != nil {
					t.Fatalf("WriteFile(spread.yaml) failed: %v", err)
				}
			}

			if tc.spreadLoop {
				err := os.Symlink("spread.yaml", filepath.Join(workspace, "spread.yaml"))
				if err != nil {
					t.Fatalf("Symlink(spread.yaml) failed: %v", err)
				}
			}

			runner := &spreadDiscoveryRunner{}

			result, err := (SnapBuildValidator{Runner: runner}).Validate(t.Context(), Input{Workspace: workspace, OutputDir: t.TempDir(), Architecture: "amd64"})
			if !errors.Is(err, tc.wantError) {
				t.Errorf("error = %v, want %v", err, tc.wantError)
			}

			if _, failure := errors.AsType[*Failure](err); failure {
				t.Errorf("filesystem error classified as proposed-change Failure: %v", err)
			}

			if result.Status != tc.wantStatus {
				t.Errorf("status = %q, want %q", result.Status, tc.wantStatus)
			}

			if len(runner.commands) != len(tc.wantArguments) {
				t.Fatalf("command count = %d, want %d", len(runner.commands), len(tc.wantArguments))
			}

			if len(result.Commands) != len(tc.wantArguments) {
				t.Fatalf("result command count = %d, want %d", len(result.Commands), len(tc.wantArguments))
			}

			for i, want := range tc.wantArguments {
				command := runner.commands[i]
				if command.Name != "snapcraft" {
					t.Errorf("command[%d].Name = %q, want snapcraft", i, command.Name)
				}

				if command.Directory != workspace {
					t.Errorf("command[%d].Directory = %q, want %q", i, command.Directory, workspace)
				}

				arguments := command.Arguments
				if len(arguments) == 0 {
					t.Fatalf("command[%d] has no arguments", i)
				}

				if arguments[0] == "pack" {
					if len(arguments) != 4 || arguments[2] != "--output" || filepath.IsAbs(arguments[3]) {
						t.Fatalf("pack arguments = %q, want project-local output", arguments)
					}

					arguments = arguments[:2]
				}

				if !slices.Equal(arguments, want) {
					t.Errorf("command[%d] arguments = %q, want %q", i, arguments, want)
				}
			}
		})
	}
}
