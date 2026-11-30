package agent

import (
	"os"
	"path/filepath"
	"strings"
	"testing"

	"hegel.dev/go/hegel"
)

func TestAttemptFeedbackCopiesCompletePatchAndDiagnostics(t *testing.T) {
	hegel.Test(t, func(ht *hegel.T) {
		patch := []byte(hegel.Draw(ht, hegel.Text().MaxSize(4000)))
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
		if err != nil || string(copied) != string(patch) {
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
