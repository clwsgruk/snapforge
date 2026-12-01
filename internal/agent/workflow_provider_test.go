package agent

import (
	"os"
	"os/exec"
	"path/filepath"
	"strings"
	"testing"
)

const providerFixtureToken = "provider-fixture-token"

const providerFixturePodman = `#!/bin/sh
set -eu
test -z "${SNAPFORGE_OPENROUTER_SECRET+x}"
printf '%s\n' "$*" >> "$PODMAN_TRACE"
for arg do
    case "$arg" in
        *:/run/provider-key:ro,Z)
            file=${arg%%:/run/provider-key:ro,Z}
            test "$(stat -c %a "$file")" = 600
            test "$(cat "$file")" = "provider-fixture-token"
            test "$PODMAN_FAIL" != launch
            exit
            ;;
    esac
done
set -- "$RUNNER_TEMP"/snapforge-provider.*
test ! -e "$1"
case "$(tail -n 1 "$PODMAN_TRACE")" in
    */health*) test "$PODMAN_FAIL" != verify ;;
    *--head*openrouter.ai* | *--noproxy*) exit 1 ;;
esac
`

func TestWorkflowProviderCredentialLifecycle(t *testing.T) {
	for _, test := range []struct {
		name       string
		mode       string
		key        string
		fail       string
		wantStatus string
		wantCalls  int
		wantError  bool
	}{
		{name: "classification without provider", mode: "optional", wantStatus: "provider-unavailable"},
		{name: "repair without provider", mode: "required", wantError: true},
		{name: "gateway ready", mode: "required", key: providerFixtureToken, wantStatus: "ready", wantCalls: 5},
		{name: "provider startup failure", mode: "required", key: providerFixtureToken, fail: "launch", wantCalls: 1, wantError: true},
		{name: "gateway verification failure", mode: "optional", key: providerFixtureToken, fail: "verify", wantCalls: 2, wantError: true},
	} {
		t.Run(test.name, func(t *testing.T) {
			command, output, trace, runner := workflowProviderCommand(t, test.mode, test.key, test.fail)

			combined, err := command.CombinedOutput()
			if (err != nil) != test.wantError || strings.Contains(string(combined), providerFixtureToken) {
				t.Errorf("provider command output = %q, err = %v, wanted error = %t", combined, err, test.wantError)
			}

			checkProviderFixtureResults(t, output, trace, runner, test.wantStatus, test.wantCalls)
		})
	}
}

func workflowProviderCommand(t *testing.T, mode, key, fail string) (*exec.Cmd, string, string, string) {
	t.Helper()

	runner := t.TempDir()
	output := filepath.Join(runner, "output")
	trace := filepath.Join(runner, "trace")
	bin := t.TempDir()

	for name, contents := range map[string]string{"podman": providerFixturePodman, "snapforge": "#!/bin/sh\nexit 1\n"} {
		if err := os.WriteFile(filepath.Join(bin, name), []byte(contents), 0o755); err != nil {
			t.Fatalf("install fixture %s: %v", name, err)
		}
	}

	command := exec.CommandContext(t.Context(), "bash", "workflow-provider.sh", mode, "fixture-agent", runner)
	command.Env = append(os.Environ(), "PATH="+bin+string(os.PathListSeparator)+os.Getenv("PATH"),
		"RUNNER_TEMP="+runner, "PODMAN_TRACE="+trace, "PODMAN_FAIL="+fail,
		"SNAPFORGE_OPENROUTER_SECRET="+key, "GITHUB_OUTPUT="+output)

	return command, output, trace, runner
}

func checkProviderFixtureResults(t *testing.T, output, trace, runner, wantStatus string, wantCalls int) {
	t.Helper()

	statusData, err := os.ReadFile(output)
	if wantStatus != "" {
		if err != nil || string(statusData) != "status="+wantStatus+"\n" {
			t.Errorf("gateway status = %q, err = %v, want %q", statusData, err, wantStatus)
		}
	} else if !os.IsNotExist(err) {
		t.Errorf("gateway status file should be absent, got %q, err = %v", statusData, err)
	}

	traceData, err := os.ReadFile(trace)
	if err != nil && !os.IsNotExist(err) {
		t.Fatalf("read Podman fixture trace: %v", err)
	}

	if calls := strings.Count(string(traceData), "\n"); calls != wantCalls {
		t.Errorf("Podman calls = %d, want %d", calls, wantCalls)
	}

	leftovers, err := filepath.Glob(filepath.Join(runner, "snapforge-provider.*"))
	if err != nil || len(leftovers) != 0 {
		t.Errorf("credential file remained after provider step: %v, err = %v", leftovers, err)
	}
}
