package agent

import (
	"os"
	"path/filepath"
	"strings"
	"testing"
)

func TestAgentJobPullCredentialAndCleanup(t *testing.T) {
	if os.Geteuid() == 0 || os.Getegid() == 0 {
		t.Skip("production Docker requires a non-root host user and group")
	}

	bin := t.TempDir()

	trace := filepath.Join(bin, "trace")
	if err := os.WriteFile(filepath.Join(bin, "docker"), []byte(sandboxFixtureDocker), 0o700); err != nil {
		t.Fatalf("install Docker fixture: %v", err)
	}

	t.Setenv("PATH", bin+string(os.PathListSeparator)+os.Getenv("PATH"))
	t.Setenv("SNAPFORGE_TEST_SANDBOX_TRACE", trace)
	t.Setenv("SNAPFORGE_REGISTRY_TOKEN", "fixture-token")

	directory := privateSandboxFixture(t)
	digest := "sha256:" + strings.Repeat("a", 64)

	image, err := PullImage(t.Context(), directory, digest, "fixture", "fixture-token")
	if err != nil || image != sandboxAgentRepo+"@"+digest {
		t.Fatalf("pull image = %q, error = %v", image, err)
	}

	entries, err := os.ReadDir(directory)
	if err != nil || len(entries) != 0 {
		t.Fatalf("pull left registry auth in the job directory: %v, %v", entries, err)
	}

	if ready, err := PrepareCredential(directory, ""); ready || err != nil {
		t.Fatalf("missing credential readiness = %v, error = %v", ready, err)
	}

	if ready, err := PrepareCredential(directory, "synthetic-provider-key"); !ready || err != nil {
		t.Fatalf("credential readiness = %v, error = %v", ready, err)
	}

	credential := filepath.Join(directory, sandboxKeyFile)

	info, err := os.Stat(credential)
	if err != nil || info.Mode().Perm() != 0o600 {
		t.Fatalf("credential file mode = %v, error = %v", info, err)
	}

	if err := Cleanup(t.Context(), directory); err != nil {
		t.Fatalf("clean up interrupted agent job: %v", err)
	}

	if _, err := os.Stat(credential); !os.IsNotExist(err) {
		t.Fatalf("cleanup did not remove the credential: %v", err)
	}

	log, err := os.ReadFile(trace)

	label := "container ls --all --quiet --filter label=" + agentJobLabel + "=" + agentJobIdentity(directory)
	if err != nil || !strings.Contains(string(log), label+"\ncontainer rm --force fixture-container\n") {
		t.Fatalf("cleanup did not remove the job's container: %q, %v", log, err)
	}
}

func privateSandboxFixture(t *testing.T) string {
	t.Helper()

	directory := filepath.Join(t.TempDir(), "job")
	if err := os.Mkdir(directory, 0o700); err != nil {
		t.Fatalf("create private job directory: %v", err)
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
    container)
        if [ "$2" = ls ]; then
            printf 'fixture-container\n'
        fi
        ;;
    *) exit 1 ;;
esac
`
