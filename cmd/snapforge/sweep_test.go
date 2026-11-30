package main

import (
	"io"
	"os"
	"path/filepath"
	"strings"
	"testing"

	"github.com/clwsgruk/snapforge/internal/operation"
)

func TestSweepCommandPublishesWorkerErrorWhenRecoveryCannotRun(t *testing.T) {
	t.Parallel()

	directory := t.TempDir()
	summaryPath := filepath.Join(directory, "summary.json")
	outputsPath := filepath.Join(directory, "github-output")
	dependencies := testWorkerDependencies(nil, io.ErrUnexpectedEOF)

	err := executeWorkerCommand(t, dependencies, "sweep", "--run-id=99", "--run-repository=clwsgruk/snapforge",
		"--output="+filepath.Join(directory, "recovered"), "--envelope-output="+summaryPath, "--github-output="+outputsPath)
	if err == nil {
		t.Fatal("sweep hid the recovery failure")
	}

	data, readErr := os.ReadFile(summaryPath)
	if readErr != nil {
		t.Fatalf("read sweep summary: %v", readErr)
	}

	summary, decodeErr := operation.Decode(data)
	if decodeErr != nil {
		t.Fatalf("decode sweep summary: %v", decodeErr)
	}

	if summary.OperationID != "op-sweep-99" || summary.Kind != operation.KindSweep || summary.Outcome != operation.OutcomeWorkerError ||
		summary.Run == nil || summary.Run.ID != 99 || summary.RecordedBy == nil || summary.RecordedBy.Workflow != "sweep.yml" {
		t.Fatalf("sweep summary = %+v", summary)
	}

	outputs, readErr := os.ReadFile(outputsPath)
	if readErr != nil {
		t.Fatalf("read sweep outputs: %v", readErr)
	}

	text := string(outputs)
	if !strings.Contains(text, "count=0\n") || !strings.Contains(text, "matrix={\"include\":[]}\n") ||
		!strings.Contains(text, "summary-event-id="+summary.EventID+"\n") {
		t.Fatalf("sweep outputs = %s", text)
	}
}
