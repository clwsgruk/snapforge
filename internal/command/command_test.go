package command

import (
	"context"
	"runtime"
	"testing"
)

func TestExecuteCapturesOutputAndExitStatus(t *testing.T) {
	if runtime.GOOS == "windows" {
		t.Skip("shell fixture is Unix-specific")
	}
	result, err := Execute(context.Background(), "sh", []string{"-c", "printf output; printf problem >&2; exit 7"}, Options{})
	if err != nil {
		t.Fatal(err)
	}
	if result.Stdout != "output" || result.Stderr != "problem" || result.ExitCode != 7 {
		t.Fatalf("result=%#v", result)
	}
}

func TestExecuteHonorsCancellation(t *testing.T) {
	ctx, cancel := context.WithCancel(context.Background())
	cancel()
	_, err := Execute(ctx, "definitely-not-started", nil, Options{})
	if err == nil {
		t.Fatal("expected canceled execution to fail")
	}
}
