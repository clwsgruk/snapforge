package validation

import (
	"errors"
	"os"
	"path/filepath"
	"testing"
)

func TestArchitectureValidatesSelectedProject(t *testing.T) {
	tests := []struct {
		name           string
		selectedRoot   string
		rootConfig     string
		selectedConfig string
		wantStatus     string
		wantFailure    bool
		wantError      error
	}{
		{
			name:        "root conflict",
			rootConfig:  "architectures: [amd64]\n",
			wantStatus:  "failed",
			wantFailure: true,
		},
		{
			name:           "SDK conflict with clean root",
			selectedRoot:   "sdk",
			rootConfig:     "name: root\n",
			selectedConfig: "architectures: [amd64]\n",
			wantStatus:     "failed",
			wantFailure:    true,
		},
		{
			name:           "SDK clean with conflicting root",
			selectedRoot:   "sdk",
			rootConfig:     "architectures: [amd64]\n",
			selectedConfig: "name: sdk\n",
			wantStatus:     "passed",
		},
		{
			name:           "selected SDK without root config",
			selectedRoot:   "sdk",
			selectedConfig: "name: sdk\n",
			wantStatus:     "passed",
		},
		{
			name:         "missing selected config does not fall back",
			selectedRoot: "sdk",
			rootConfig:   "name: root\n",
			wantStatus:   "failed",
			wantError:    os.ErrNotExist,
		},
	}
	for _, tc := range tests {
		t.Run(tc.name, func(t *testing.T) {
			workspace := t.TempDir()

			workflow := "name: Build\njobs:\n  build:\n    steps:\n      - uses: snapcore/action-build@v1\n        with:\n          build-on: amd64\n"
			if tc.selectedRoot != "" {
				workflow += "          snapcraft-project-root: " + tc.selectedRoot + "\n"

				err := os.Mkdir(filepath.Join(workspace, tc.selectedRoot), 0o750)
				if err != nil {
					t.Fatalf("Mkdir(selected project) failed: %v", err)
				}
			}

			writeArchitectureFixture(t, workspace, ".github/workflows/build.yaml", workflow)

			if tc.rootConfig != "" {
				writeArchitectureFixture(t, workspace, "snapcraft.yaml", tc.rootConfig)
			}

			if tc.selectedConfig != "" {
				writeArchitectureFixture(t, workspace, filepath.Join(tc.selectedRoot, "snapcraft.yaml"), tc.selectedConfig)
			}

			result, err := (ArchitectureValidator{}).Validate(t.Context(), Input{Workspace: workspace, WorkflowPath: ".github/workflows/build.yaml", RequiredValidators: []string{"snapcraft-architecture"}})
			if result.Status != tc.wantStatus {
				t.Errorf("status = %q, want %q", result.Status, tc.wantStatus)
			}

			_, failure := errors.AsType[*Failure](err)
			if failure != tc.wantFailure {
				t.Errorf("error = %v, Failure = %v, want %v", err, failure, tc.wantFailure)
			}

			if tc.wantError != nil {
				if !errors.Is(err, tc.wantError) {
					t.Errorf("error = %v, want %v", err, tc.wantError)
				}
			} else if !tc.wantFailure && err != nil {
				t.Errorf("unexpected error: %v", err)
			}
		})
	}
}

func writeArchitectureFixture(t *testing.T, workspace, name, contents string) {
	t.Helper()

	path := filepath.Join(workspace, name)

	err := os.MkdirAll(filepath.Dir(path), 0o750)
	if err != nil {
		t.Fatalf("MkdirAll(fixture parent) failed: %v", err)
	}

	err = os.WriteFile(path, []byte(contents), 0o640)
	if err != nil {
		t.Fatalf("WriteFile(%s) failed: %v", name, err)
	}
}
