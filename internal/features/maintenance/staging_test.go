package maintenance

import (
	"context"
	"os"
	"strings"
	"testing"

	"github.com/clwsgruk/snapforge/internal/artifact"
	"github.com/clwsgruk/snapforge/internal/features/remediation"
	"github.com/clwsgruk/snapforge/internal/state"
)

type patchInspectingStager struct {
	writePolicyStager
	path, content string
}

func (s *patchInspectingStager) Stage(ctx context.Context, input remediation.StageInput) (remediation.StageResult, error) {
	s.path = input.PatchPath

	data, err := os.ReadFile(input.PatchPath)
	if err != nil {
		return remediation.StageResult{}, err
	}

	s.content = string(data)

	return s.writePolicyStager.Stage(ctx, input)
}

func TestStagingUsesVerifiedPrivateArtifactCopy(t *testing.T) {
	for _, scenario := range []string{"changed-runner-output", "corrupt-artifact", "writes-disabled"} {
		t.Run(scenario, func(t *testing.T) {
			store, err := state.New(t.TempDir())
			if err != nil {
				t.Fatalf("open staging test metadata: %v", err)
			}

			t.Cleanup(func() {
				closeErr := store.Close()
				if closeErr != nil {
					t.Errorf("close staging test metadata: %v", closeErr)
				}
			})

			blobs, err := artifact.New(t.TempDir(), store, 1024)
			if err != nil {
				t.Fatalf("open staging test artifacts: %v", err)
			}

			patch, err := blobs.Put(t.Context(), artifact.Record{
				ExecutionID: "classification", Repository: "snapcrafters/example", Kind: "patch", Pinned: true,
			}, strings.NewReader("validated patch"), 1024)
			if err != nil {
				t.Fatalf("persist validated patch: %v", err)
			}

			if scenario == "corrupt-artifact" {
				writeFileErr := os.WriteFile(patch.Path, []byte("different patch"), 0o600)
				if writeFileErr != nil {
					t.Fatalf("corrupt fixture artifact: %v", writeFileErr)
				}
			}

			stager := &patchInspectingStager{}
			service := &Service{artifacts: blobs, stager: stager}
			service.config.Store(&Config{WritesEnabled: scenario != "writes-disabled"})

			_, err = service.stageValidatedPatch(t.Context(), remediation.StageInput{
				Repository: patch.Repository, PatchPath: "/runner/path/no-longer-available", BaseSHA: "base",
			}, patch)
			if scenario != "changed-runner-output" {
				if err == nil || stager.stages.Load() != 0 {
					t.Fatalf("unsafe stage accepted: scenario=%s err=%v calls=%d", scenario, err, stager.stages.Load())
				}

				return
			}

			if err != nil || stager.content != "validated patch" || stager.path == patch.Path {
				t.Fatalf("stage used wrong content: path=%s content=%q err=%v", stager.path, stager.content, err)
			}

			_, statErr := os.Stat(stager.path)
			if !os.IsNotExist(statErr) {
				t.Fatalf("private staging copy remains: %v", statErr)
			}
		})
	}
}
