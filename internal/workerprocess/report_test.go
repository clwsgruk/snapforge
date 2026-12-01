package workerprocess

import (
	"errors"
	"os"
	"path/filepath"
	"strings"
	"testing"

	"hegel.dev/go/hegel"
)

func TestGitHubOutputValueCannotInjectAnotherOutput(t *testing.T) {
	hegel.Test(t, func(ht *hegel.T) {
		value := hegel.Draw(ht, hegel.Text().MaxSize(100))
		path := filepath.Join(t.TempDir(), "outputs")

		err := AppendGitHubOutputs(path, map[string]string{"value": value})
		if strings.ContainsAny(value, "\r\n\x00") {
			if !errors.Is(err, errGitHubOutput) {
				ht.Fatalf("append multiline or invalid output: %v", err)
			}

			return
		}

		if err != nil {
			ht.Fatalf("append GitHub output: %v", err)
		}

		data, err := os.ReadFile(path)
		if err != nil || string(data) != "value="+value+"\n" {
			ht.Fatalf("read GitHub outputs: %q, %v", data, err)
		}
	})
}

func TestGitHubOutputPreservesLiteralPercentEscapes(t *testing.T) {
	path := filepath.Join(t.TempDir(), "outputs")

	err := AppendGitHubOutputs(path, map[string]string{"z": "x=%25%0A", "a": "first"})
	if err != nil {
		t.Fatalf("write Actions report: %v", err)
	}

	data, err := os.ReadFile(path)
	if err != nil || string(data) != "a=first\nz=x=%25%0A\n" {
		t.Fatalf("GitHub outputs = %q, %v", data, err)
	}

	if err := AppendGitHubOutputs(path, map[string]string{"bad\n=output": "x"}); !errors.Is(err, errGitHubOutput) {
		t.Fatalf("append invalid output key: %v", err)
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
