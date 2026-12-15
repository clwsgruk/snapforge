package agent

import (
	"bytes"
	"errors"
	"os"
	"path/filepath"
	"strings"
	"testing"

	"hegel.dev/go/hegel"
)

func TestAttemptFeedbackCopiesCompletePatchAndDiagnostics(t *testing.T) {
	hegel.Test(t, func(ht *hegel.T) {
		patch := hegel.Draw(ht, hegel.Binary(0, 4000))
		diagnostic := hegel.Draw(ht, hegel.Text().MaxSize(500))

		source := filepath.Join(t.TempDir(), "previous.patch")
		if err := os.WriteFile(source, patch, 0o600); err != nil {
			ht.Fatalf("write previous patch: %v", err)
		}

		_, provider, err := prepareAttemptOutput(t.TempDir(), Task{
			OutputContract: MaintenanceResultContract,
			Feedback:       &Feedback{PatchPath: source, Diagnostics: []string{diagnostic}},
		})
		if err != nil {
			ht.Fatalf("prepare feedback output: %v", err)
		}

		copied, err := os.ReadFile(filepath.Join(provider, "previous.patch"))
		if err != nil || !bytes.Equal(copied, patch) {
			ht.Fatalf("complete patch was not copied: %v", err)
		}

		diagnostics, err := os.ReadFile(filepath.Join(provider, "diagnostics.txt"))
		if err != nil || string(diagnostics) != diagnostic+"\n" {
			ht.Fatalf("diagnostics were not preserved: %q, %v", diagnostics, err)
		}

		task, err := os.ReadFile(filepath.Join(provider, "task.json"))
		if err != nil || strings.Contains(string(task), source) {
			ht.Fatal("host patch path leaked into the provider task")
		}
	}, hegel.WithTestCases(30))
}

func TestFeedbackByteLimits(t *testing.T) {
	source := filepath.Join(t.TempDir(), "candidate.patch")
	if err := os.WriteFile(source, nil, 0o600); err != nil {
		t.Fatal(err)
	}

	for _, extra := range []int{0, 1} {
		if err := os.Truncate(source, 16<<20+int64(extra)); err != nil {
			t.Fatal(err)
		}

		output := t.TempDir()

		err := copyAttemptFeedback(output, &Feedback{PatchPath: source})
		if extra == 1 {
			if !errors.Is(err, errInvalidOutputFile) {
				t.Fatalf("oversized patch: %v", err)
			}
		} else if stat, statErr := os.Stat(filepath.Join(output, "previous.patch")); err != nil || statErr != nil || stat.Size() != 16<<20 {
			t.Fatalf("exactly 16 MiB: %v, %v", err, statErr)
		}

		// Two bytes for é, two between checks and one for the terminal newline.
		checks := []string{"é", strings.Repeat("x", 64<<10-5+extra)}

		err = copyAttemptFeedback(output, &Feedback{Diagnostics: checks})
		if extra == 1 {
			if !errors.Is(err, errValidatorFeedbackTooLarge) {
				t.Fatalf("oversized diagnostics: %v", err)
			}
		} else if data, readErr := os.ReadFile(filepath.Join(output, "diagnostics.txt")); err != nil || readErr != nil || string(data) != "é\n\n"+checks[1]+"\n" {
			t.Fatalf("exactly 64 KiB: %v, %v", err, readErr)
		}
	}
}
