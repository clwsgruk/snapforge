package agent

import (
	"errors"
	"os"
	"path/filepath"
	"strings"
	"testing"
)

func TestSandboxMissingProviderCredential(t *testing.T) {
	image := sandboxAgentRepo + "@sha256:" + strings.Repeat("a", 64)

	for _, purpose := range []Purpose{Classify, Remediate} {
		t.Run(string(purpose), func(t *testing.T) {
			directory := privateSandboxFixture(t)

			sandbox, err := newSandbox(directory, purpose, image)
			if err != nil {
				t.Fatalf("create sandbox fixture: %v", err)
			}

			if err := sandbox.persist(); err != nil {
				t.Fatalf("save sandbox fixture: %v", err)
			}

			status, err := StartSandboxProvider(t.Context(), directory, "/fixture-worker", "")
			if purpose == Classify && (status != "provider-unavailable" || err != nil) {
				t.Fatalf("classification status = %q, error = %v", status, err)
			}

			if purpose == Remediate && (status != "" || !errors.Is(err, errSandboxProvider)) {
				t.Fatalf("repair status = %q, error = %v", status, err)
			}
		})
	}
}

func TestPrepareSandboxCleansUpAfterPartialNetworkFailure(t *testing.T) {
	if os.Geteuid() == 0 || os.Getegid() == 0 {
		t.Skip("production Docker requires a non-root host user and group")
	}

	bin := t.TempDir()

	trace := filepath.Join(bin, "trace")
	if err := os.WriteFile(filepath.Join(bin, "docker"), []byte(sandboxFixtureDocker), 0o700); err != nil {
		t.Fatalf("install sandbox Docker fixture: %v", err)
	}

	t.Setenv("PATH", bin+string(os.PathListSeparator)+os.Getenv("PATH"))
	t.Setenv("SNAPFORGE_TEST_SANDBOX_TRACE", trace)
	t.Setenv("SNAPFORGE_REGISTRY_TOKEN", "fixture-token")

	directory := privateSandboxFixture(t)

	_, err := PrepareSandbox(t.Context(), directory, Classify, "sha256:"+strings.Repeat("a", 64), "fixture", "fixture-token")
	if err == nil || !strings.Contains(err.Error(), "create the sidecar egress network") {
		t.Fatalf("prepare error = %v", err)
	}

	log, err := os.ReadFile(trace)
	if err != nil || !strings.Contains(string(log), "network rm fixture-network") {
		t.Fatalf("sandbox did not remove the partially created network: %q, %v", log, err)
	}

	entries, err := os.ReadDir(directory)
	if err != nil || len(entries) != 0 {
		t.Fatalf("sandbox left files after failed preparation: %v, %v", entries, err)
	}
}

func privateSandboxFixture(t *testing.T) string {
	t.Helper()

	directory := filepath.Join(t.TempDir(), "sandbox")
	if err := os.Mkdir(directory, 0o700); err != nil {
		t.Fatalf("create private sandbox directory: %v", err)
	}

	return directory
}

const sandboxFixtureDocker = `#!/bin/sh
set -eu
config="$2"
test "$1" = --config
test "$3" = --host
test "$4" = unix:///var/run/docker.sock
shift 4
printf '%s\n' "$*" >> "$SNAPFORGE_TEST_SANDBOX_TRACE"
case "$1" in
    info) printf 'linux\n' ;;
    pull)
        test -z "${SNAPFORGE_REGISTRY_TOKEN+x}"
        grep -q Zml4dHVyZTpmaXh0dXJlLXRva2Vu "$config/config.json"
        ;;
    network)
        case "$*" in
            "network create"*-egress) exit 1 ;;
            "network ls"*) printf 'fixture-network\n' ;;
        esac
        ;;
esac
`
