package validation

import (
	"context"
	"errors"
	"os"
	"path/filepath"
	"strings"
	"testing"
)

type cleanupBlockingValidator struct {
	err error
}

func (cleanupBlockingValidator) ID() string { return "cleanup-blocker" }

func (v cleanupBlockingValidator) Validate(_ context.Context, input Input) (Result, error) {
	path := filepath.Join(input.OutputDir, "validation.snap")

	err := os.Mkdir(path, 0o750)
	if err != nil {
		return Result{}, err
	}

	err = os.WriteFile(filepath.Join(path, "retained"), []byte("evidence"), 0o600)
	if err != nil {
		return Result{}, err
	}

	return Result{ValidatorID: v.ID(), Status: "passed"}, v.err
}

func TestCleanupErrorRemainsOperationalAfterValidation(t *testing.T) {
	for _, test := range []struct {
		name string
		err  error
	}{
		{name: "passed"},
		{name: "cancelled", err: context.Canceled},
		{name: "rejected", err: &Failure{Reason: "proposal rejected"}},
	} {
		t.Run(test.name, func(t *testing.T) {
			registry, err := New(cleanupBlockingValidator{err: test.err})
			if err != nil {
				t.Fatalf("create validation registry: %v", err)
			}

			_, err = registry.Validate(t.Context(), Input{
				Repository: "snapcrafters/example", Workspace: t.TempDir(),
				BaseSHA: "abc", OutputDir: t.TempDir(),
			})
			if err == nil {
				t.Fatal("expected nonempty snap directory to prevent cleanup")
			}

			_, isFilesystemError := errors.AsType[*os.PathError](err)
			if !isFilesystemError {
				t.Fatalf("cleanup error lost its filesystem cause: %v", err)
			}

			_, isValidationFailure := errors.AsType[*Failure](err)
			if isValidationFailure {
				t.Fatalf("cleanup failure must not be classified as a rejected proposal: %v", err)
			}

			if test.err != nil && !strings.Contains(err.Error(), test.err.Error()) {
				t.Fatalf("lost validation diagnostic: %v", err)
			}

			if errors.Is(test.err, context.Canceled) && !errors.Is(err, context.Canceled) {
				t.Fatalf("lost cancellation: %v", err)
			}
		})
	}
}
