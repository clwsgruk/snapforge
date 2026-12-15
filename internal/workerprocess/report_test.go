package workerprocess

import (
	"errors"
	"os"
	"path/filepath"
	"strings"
	"testing"

	"hegel.dev/go/hegel"
)

func TestGitHubOutputsAppendSortedLiteralValues(t *testing.T) {
	path := filepath.Join(t.TempDir(), "outputs")
	hegel.Test(t, func(ht *hegel.T) {
		value := hegel.Draw(ht, hegel.Text().MaxSize(100).ExcludeCharacters("\r\n\x00"))
		if err := os.WriteFile(path, []byte("prior=yes\n"), 0o600); err != nil {
			ht.Fatal(err)
		}

		if err := AppendGitHubOutputs(path, map[string]string{"z-1": "x=%25%0A\t", "_a": value}); err != nil {
			ht.Fatal(err)
		}

		data, err := os.ReadFile(path)
		if err != nil || string(data) != "prior=yes\n_a="+value+"\nz-1=x=%25%0A\t\n" {
			ht.Fatalf("outputs = %q, %v", data, err)
		}
	}, hegel.WithTestCases(1000))
}

func TestInvalidOutputLeavesFileUnchanged(t *testing.T) {
	path := filepath.Join(t.TempDir(), "outputs")

	const prior = "prior=yes\n"
	if err := os.WriteFile(path, []byte(prior), 0o600); err != nil {
		t.Fatal(err)
	}

	hegel.Test(t, func(ht *hegel.T) {
		value := hegel.Draw(ht, hegel.Text().MaxSize(100).ExcludeCharacters("\r\n\x00"))

		for key, invalid := range map[string]string{
			"": value, "0a": value, "-a": value, "a:": value, "a=": value, "a\n": value,
			"CR": value + "\rextra=1", "LF": value + "\nextra=1", "NUL": value + "\x00extra=1",
		} {
			entries := map[string]string{"ok": "one", key: invalid, "z": "two"}
			if err := AppendGitHubOutputs(path, entries); !errors.Is(err, errGitHubOutput) {
				ht.Fatalf("accepted %q=%q: %v", key, invalid, err)
			}
		}

		if data, err := os.ReadFile(path); err != nil || string(data) != prior {
			ht.Fatalf("changed outputs %q, %v", data, err)
		}
	}, hegel.WithTestCases(1000))
}

func TestOptionalGitHubOutput(t *testing.T) {
	path := filepath.Join(t.TempDir(), "outputs")

	invalid := map[string]string{"key": "a\nb"}
	if err := AppendGitHubOutputs("", invalid); err != nil {
		t.Fatal(err)
	}

	if err := AppendGitHubOutputs(path, invalid); !errors.Is(err, errGitHubOutput) {
		t.Fatalf("invalid output: %v", err)
	}

	if _, err := os.Stat(path); !errors.Is(err, os.ErrNotExist) {
		t.Fatalf("invalid output created a file: %v", err)
	}
}

var errPhaseFailed = errors.New("phase failed")

func TestGitHubGroupClosesAfterPhaseError(t *testing.T) {
	t.Setenv("GITHUB_ACTIONS", "true")

	var log strings.Builder

	runPhase := func() error {
		end, err := StartGitHubGroup(&log, "Validate 10%\n::error::injected")
		if err != nil {
			return err
		}

		defer end()

		return errPhaseFailed
	}
	if err := runPhase(); !errors.Is(err, errPhaseFailed) {
		t.Fatalf("phase error = %v, want %v", err, errPhaseFailed)
	}

	want := "::group::Validate 10%25%0A::error::injected\n::endgroup::\n"
	if got := log.String(); got != want {
		t.Fatalf("group log = %q, want %q", got, want)
	}
}

func TestGitHubReportingIsOptionalAndRedactsSummary(t *testing.T) {
	t.Setenv("GITHUB_ACTIONS", "")
	t.Setenv("GITHUB_STEP_SUMMARY", "")

	var log strings.Builder

	end, err := StartGitHubGroup(&log, "Repair")
	if err != nil {
		t.Fatalf("write Actions report: %v", err)
	}

	end()

	if log.Len() > 0 {
		t.Fatalf("local invocation produced Actions commands: %q", &log)
	}

	if err := AppendGitHubSummary("ignored"); err != nil {
		t.Fatalf("write Actions report: %v", err)
	}

	path := filepath.Join(t.TempDir(), "summary")
	t.Setenv("GITHUB_STEP_SUMMARY", path)

	const credential = "ghp_abcdefghijk123456789"

	if err := AppendGitHubSummary("### Repair\n\nprovider token=" + credential); err != nil {
		t.Fatalf("write Actions report: %v", err)
	}

	data, err := os.ReadFile(path)
	if err != nil || strings.Contains(string(data), credential) || !strings.Contains(string(data), "token=[redacted]") {
		t.Fatalf("summary = %q, %v", data, err)
	}
}

func TestReportAttachmentBudget(t *testing.T) {
	const (
		limit  = (1 << 20) - 96
		notice = "\nThe full report is available in this job's log.\n"
	)

	for _, size := range []int{limit - 1, limit, limit + 1} {
		path := filepath.Join(t.TempDir(), "summary")
		t.Setenv("GITHUB_STEP_SUMMARY", path)

		const row = "| example |\n"

		body := row + strings.Repeat("a", size-len(row)-1) + "\n"

		want := body
		if size > limit {
			want = row + notice
		}

		if err := AppendGitHubReport(body); err != nil {
			t.Fatal(err)
		}

		if data, err := os.ReadFile(path); err != nil || string(data) != want {
			t.Fatalf("summary for %d bytes was %d bytes, %v", size, len(data), err)
		}
	}
}
