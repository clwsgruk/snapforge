package validation

import (
	"context"
	"errors"
	"os"
	"path/filepath"
	"testing"
)

type snapConsumer struct {
	err error
}

func (snapConsumer) ID() string { return "snap-consumer" }

func (v snapConsumer) Validate(_ context.Context, input Input) (Result, error) {
	if _, err := os.Stat(filepath.Join(input.OutputDir, "validation.snap")); err != nil {
		return Result{}, err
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
		{name: "worker error", err: errors.New("worker unavailable")},
	} {
		t.Run(test.name, func(t *testing.T) {
			workspace, output := t.TempDir(), t.TempDir()
			log := filepath.Join(output, "snapcraft-build.log")
			if err := os.WriteFile(log, []byte("build evidence"), 0o640); err != nil {
				t.Fatalf("write build log: %v", err)
			}
			registry, err := New(SnapBuildValidator{Runner: &fakeRunner{produceSnap: true}}, snapConsumer{err: test.err})
			if err != nil {
				t.Fatalf("create registry: %v", err)
			}
			results, err := registry.Validate(t.Context(), Input{
				Repository: "snapcrafters/example", Workspace: workspace, BaseSHA: "abc", OutputDir: output,
			})
			if !errors.Is(err, test.err) || len(results) != 2 {
				t.Fatalf("validation = %+v, %v; want dependent validator and error %v", results, err, test.err)
			}
			if _, err := os.Stat(filepath.Join(output, "validation.snap")); !errors.Is(err, os.ErrNotExist) {
				t.Fatalf("temporary snap retained after validation: %v", err)
			}
			if contents, err := os.ReadFile(log); err != nil || string(contents) != "build evidence" {
				t.Fatalf("build evidence lost: %q, %v", contents, err)
			}
		})
	}
}
