package validation

import (
	"context"
	"errors"
	"os"
	"path/filepath"
	"testing"
)

var errWorkerUnavailable = errors.New("worker unavailable")

type snapConsumer struct {
	err error
}

func (snapConsumer) ID() string { return "snap-consumer" }

func (v snapConsumer) Validate(_ context.Context, input Input) (Result, error) {
	_, statErr := os.Stat(filepath.Join(input.OutputDir, "validation.snap"))
	if statErr != nil {
		return Result{}, statErr
	}

	if v.err != nil {
		return Result{ValidatorID: v.ID(), Status: "failed"}, v.err
	}

	return Result{ValidatorID: v.ID(), Status: "passed"}, nil
}

func TestRegistryDiscardsSnapAfterDependentValidation(t *testing.T) {
	for _, test := range []struct {
		name string
		err  error
	}{
		{name: "success"},
		{name: "rejected", err: &Failure{Reason: "desktop entry rejected"}},
		{name: "worker error", err: errWorkerUnavailable},
	} {
		t.Run(test.name, func(t *testing.T) {
			workspace, output := t.TempDir(), t.TempDir()
			log := filepath.Join(output, "snapcraft-build.log")

			writeFileErr := os.WriteFile(log, []byte("build evidence"), 0o640)
			if writeFileErr != nil {
				t.Fatalf("write build log: %v", writeFileErr)
			}

			registry, err := New(SnapBuildValidator{Runner: &packArtifactRunner{produceSnap: true}}, snapConsumer{err: test.err})
			if err != nil {
				t.Fatalf("create registry: %v", err)
			}

			results, err := registry.Validate(t.Context(), Input{
				Repository: "snapcrafters/example", Workspace: workspace, BaseSHA: "abc", OutputDir: output,
			})
			if !errors.Is(err, test.err) || len(results) != 2 {
				t.Fatalf("validation = %+v, %v; want dependent validator and error %v", results, err, test.err)
			}

			_, statErr := os.Stat(filepath.Join(output, "validation.snap"))
			if !errors.Is(statErr, os.ErrNotExist) {
				t.Fatalf("temporary snap retained after validation: %v", statErr)
			}

			readFileContents, readFileErr := os.ReadFile(log)
			if readFileErr != nil || string(readFileContents) != "build evidence" {
				t.Fatalf("build evidence lost: %q, %v", readFileContents, readFileErr)
			}
		})
	}
}
