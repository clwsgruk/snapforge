package collection

import (
	"context"
	"errors"
	"fmt"
	"strings"
	"testing"
	"time"
)

func TestTrimLinesKeepsLateFailures(t *testing.T) {
	lines := []string{}
	for i := 0; i < 20; i++ {
		lines = append(lines, fmt.Sprintf("setup %d", i))
	}
	lines = append(lines, "snapcraft internal error: BadRequest()", "Process completed with exit code 1.")
	excerpt := trimLines(strings.Join(lines, "\n"), 8)
	joined := strings.Join(excerpt, "\n")
	if !strings.Contains(joined, "BadRequest") || !strings.Contains(joined, "exit code 1") || len(excerpt) > 8 {
		t.Fatalf("excerpt=%v", excerpt)
	}
}

func TestTrimLinesKeepsUnsupportedDiagnostics(t *testing.T) {
	lines := []string{}
	for i := 0; i < 20; i++ {
		lines = append(lines, fmt.Sprintf("build output %d", i))
	}
	diagnostic := "Base 'core20' is not supported by this version of Snapcraft."
	lines = append(lines[:10], append([]string{diagnostic}, lines[10:]...)...)
	excerpt := trimLines(strings.Join(lines, "\n"), 8)
	if joined := strings.Join(excerpt, "\n"); !strings.Contains(joined, diagnostic) || len(excerpt) > 8 {
		t.Fatalf("excerpt=%v, want bounded unsupported-base diagnostic", excerpt)
	}
}

type blockingGateway struct{ started chan struct{} }

func (g blockingGateway) Get(ctx context.Context, _ string, _ any) error {
	close(g.started)
	<-ctx.Done()
	return ctx.Err()
}

func (blockingGateway) FailedRunLog(context.Context, string, string, string) (string, string, int, error) {
	return "", "", 0, nil
}

func TestCollectStopsWhenContextIsCancelled(t *testing.T) {
	ctx, cancel := context.WithCancel(t.Context())
	started := make(chan struct{})
	result := make(chan error, 1)
	options := Options{StateDir: t.TempDir(), TokenatorRepository: "snapcrafters/tokenator", TokenatorPath: "tokenator.yaml"}
	go func() {
		_, err := New(blockingGateway{started: started}).DiscoverRepositories(ctx, options)
		result <- err
	}()
	<-started
	cancel()
	select {
	case err := <-result:
		if !errors.Is(err, context.Canceled) {
			t.Fatalf("err=%v", err)
		}
	case <-time.After(time.Second):
		t.Fatal("collector did not stop after cancellation")
	}
}
