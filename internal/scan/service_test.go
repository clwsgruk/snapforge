package scan

import (
	"context"
	"fmt"
	"strings"
	"testing"
	"time"

	"github.com/clwsgruk/snapforge/internal/triage"
)

func TestExtractLogKeepsLateFailures(t *testing.T) {
	lines := []string{}
	for i := range 20 {
		lines = append(lines, fmt.Sprintf("setup %d", i))
	}

	lines = append(lines, "snapcraft internal error: BadRequest()", "Process completed with exit code 1.")
	excerpt := extractLog(strings.Join(lines, "\n"), 8).Lines

	joined := strings.Join(excerpt, "\n")
	if !strings.Contains(joined, "BadRequest") || !strings.Contains(joined, "exit code 1") || len(excerpt) > 8 {
		t.Fatalf("excerpt=%v", excerpt)
	}
}

func TestExtractLogReservesTerminalFailureDespiteEarlierErrorNoise(t *testing.T) {
	lines := []string{"setup"}
	for i := range 1000 {
		lines = append(lines, fmt.Sprintf("%d Command errors (if any): b''", i))
	}

	lines = append(lines, "snapcraft internal error: ServerError()", "Process completed with exit code 1.", "cleanup")
	for _, limit := range []int{8, 40, 160} {
		excerpt := extractLog(strings.Join(lines, "\n"), limit).Lines
		if len(excerpt) > limit || !strings.Contains(strings.Join(excerpt, "\n"), "snapcraft internal error: ServerError()") {
			t.Fatalf("limit=%d excerpt=%v, want terminal failure", limit, excerpt)
		}
	}

	for _, limit := range []int{-1, 0, 1} {
		if excerpt := extractLog(strings.Join(lines, "\n"), limit).Lines; len(excerpt) > max(0, limit) {
			t.Fatalf("limit=%d excerpt=%v, want bounded excerpt", limit, excerpt)
		}
	}
}

func TestExtractLogKeepsUnsupportedDiagnostics(t *testing.T) {
	lines := []string{}
	for i := range 20 {
		lines = append(lines, fmt.Sprintf("build output %d", i))
	}

	diagnostic := "Base 'core20' is not supported by this version of Snapcraft."
	lines = append(lines[:10], append([]string{diagnostic}, lines[10:]...)...)

	excerpt := extractLog(strings.Join(lines, "\n"), 8).Lines
	if joined := strings.Join(excerpt, "\n"); !strings.Contains(joined, diagnostic) || len(excerpt) > 8 {
		t.Fatalf("excerpt=%v, want bounded unsupported-base diagnostic", excerpt)
	}
}

func TestExtractLogKeepsMissingInstallSourceAheadOfWrapperNoise(t *testing.T) {
	lines := []string{"runner setup"}
	for i := range 200 {
		lines = append(lines, fmt.Sprintf("build output %d", i))
	}

	lines = append(lines,
		"install -m 644 NEWS README /build/install/usr/local/share/doc/opentyrian/",
		"install: cannot stat 'README': No such file or directory",
		"make: *** [Makefile:148: install] Error 1",
	)
	for range 50 {
		lines = append(lines, "Error: Instance is not running")
	}

	lines = append(lines, "Process completed with exit code 1.")

	excerpt := extractLog(strings.Join(lines, "\n"), 40).Lines

	joined := strings.Join(excerpt, "\n")
	if !strings.Contains(joined, "install -m 644 NEWS README") ||
		!strings.Contains(joined, "cannot stat 'README': No such file or directory") ||
		len(excerpt) > 40 {
		t.Fatalf("excerpt=%v, want bounded missing-source diagnostic with command context", excerpt)
	}
}

type blockingGateway struct{ started chan struct{} }

func (g blockingGateway) Get(ctx context.Context, _ string, _ any) error {
	select {
	case g.started <- struct{}{}:
	default:
	}

	<-ctx.Done()

	return ctx.Err()
}

func (blockingGateway) JobLog(context.Context, string, string) (string, error) {
	return "", nil
}

func TestCollectStopsWhenContextIsCancelled(t *testing.T) {
	ctx, cancel := context.WithCancel(t.Context())
	defer cancel()

	started := make(chan struct{}, 1)
	result := make(chan RepositoryResult, 1)

	go func() {
		service := New(blockingGateway{started: started})
		result <- service.collectRepositoryResult(ctx, (Options{}).withDefaults(), triage.New(nil, nil),
			"snapcrafters/example", "scan:scan-1:snapcrafters/example")
	}()

	select {
	case <-started:
		cancel()
	case <-time.After(time.Second):
		t.Fatal("collector did not start")
	}

	select {
	case observed := <-result:
		if observed.Complete || observed.Error == "" {
			t.Fatalf("cancelled observation = %+v", observed)
		}
	case <-time.After(time.Second):
		t.Fatal("collector did not stop after cancellation")
	}
}

func TestExtractLogRetainsRemoteSourceSubmissionFailure(t *testing.T) {
	diagnostic := "Could not find repository at path ~snapcrafters-bot/snapcrafters-bot-craft-remote-build/+git/snapcraft-terraform-ee4c2fcabb3ea945b93173a962b70673"
	lines := strings.Split(strings.Repeat("setup output\n", 100), "\n")
	lines = append(lines, "Starting new build. It may take a while to upload large projects.", diagnostic,
		"For more information, check out: https://documentation.ubuntu.com/snapcraft/9.0.1/explanation/remote-build",
		"Full execution log: '/home/runner/.local/state/snapcraft/log/snapcraft.log'",
		"ls: cannot access 'terraform_arm64.txt': No such file or directory",
		"ls: cannot access 'snapcraft-terraform*arm64*.txt': No such file or directory",
		"Could not find build log", "Could not find snap artefact 'terraform_1.16.3_arm64.snap'",
		"##[error]Process completed with exit code 1.")
	lines = append(lines, strings.Split(strings.Repeat("Post job cleanup\n", 40), "\n")...)

	excerpt := extractLog(strings.Join(lines, "\n"), 80).Lines
	if len(excerpt) > 80 || !strings.Contains(strings.Join(excerpt, "\n"), diagnostic) {
		t.Fatalf("excerpt=%v, want bounded remote source submission diagnostic", excerpt)
	}
}
