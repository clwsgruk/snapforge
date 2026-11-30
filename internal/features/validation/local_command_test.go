package validation

import (
	"os"
	"path/filepath"
	"strings"
	"testing"

	"hegel.dev/go/hegel"
)

func TestLocalValidationEnvironmentDropsCredentialShapes(t *testing.T) {
	hegel.Test(t, func(ht *hegel.T) {
		secret := hegel.Draw(ht, hegel.FromRegex(`[A-Za-z0-9]{8,80}`, true))
		name := hegel.Draw(ht, hegel.SampledFrom([]string{
			"GITHUB_TOKEN", "ACTIONS_RUNTIME_TOKEN", "OPENROUTER_API_KEY", "SNAPCRAFT_STORE_CREDENTIALS", "PRIVATE_KEY",
			"GITHUB_ENV", "GITHUB_OUTPUT", "RUNNER_TEMP", "HOME", "XDG_RUNTIME_DIR",
		}))
		environment := localValidationEnvironment([]string{"PATH=/bin", name + "=" + secret, "GIT_DIR=/runner"}, "/private/validator-home")

		for _, value := range environment {
			if strings.Contains(value, secret) || strings.HasPrefix(value, "GIT_DIR=") {
				ht.Fatalf("credential or Git override survived: %s", value)
			}
		}
	}, hegel.WithTestCases(40))
}

func TestLocalCommandRunnerScrubsChildEnvironment(t *testing.T) {
	bin := t.TempDir()
	tool := filepath.Join(bin, "actionlint")

	script := `#!/bin/sh
set -eu
if env | grep -E 'TOKEN=|API_KEY=|CREDENTIALS=|GITHUB_(ENV|OUTPUT)=|RUNNER_TEMP='; then
    exit 99
fi
echo 'clean validation output'
exit 7
`
	if err := os.WriteFile(tool, []byte(script), 0o755); err != nil {
		t.Fatalf("install fake actionlint: %v", err)
	}

	t.Setenv("PATH", bin+string(os.PathListSeparator)+os.Getenv("PATH"))
	t.Setenv("GITHUB_TOKEN", "github-secret")
	t.Setenv("ACTIONS_RUNTIME_TOKEN", "runtime-secret")
	t.Setenv("OPENROUTER_API_KEY", "provider-secret")
	t.Setenv("SNAPCRAFT_STORE_CREDENTIALS", "store-secret")
	t.Setenv("GITHUB_ENV", "/runner/environment")
	t.Setenv("GITHUB_OUTPUT", "/runner/output")
	t.Setenv("RUNNER_TEMP", "/runner/temp")

	logPath := filepath.Join(t.TempDir(), "actionlint.log")

	exit, _, err := (LocalCommandRunner{}).Run(t.Context(), Command{
		Name: "actionlint", Directory: t.TempDir(), LogPath: logPath,
	})
	if err != nil || exit != 7 {
		t.Fatalf("Run() exit=%d err=%v, want completed exit 7", exit, err)
	}

	log, err := os.ReadFile(logPath)
	if err != nil || strings.TrimSpace(string(log)) != "clean validation output" {
		t.Fatalf("validation log = %q, %v", log, err)
	}

	if err := (LocalCommandRunner{}).CheckTools(t.Context(), []string{"actionlint"}); err != nil {
		t.Fatalf("CheckTools() rejected installed tool: %v", err)
	}
}
