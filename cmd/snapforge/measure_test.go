package main

import (
	"io"
	"os"
	"path/filepath"
	"strings"
	"testing"
	"time"

	"github.com/clwsgruk/snapforge/internal/databranch"
	"github.com/clwsgruk/snapforge/internal/operation"
)

func TestMeasureCommandPublishesWorkerErrorWhenMeasurementFails(t *testing.T) {
	t.Parallel()

	directory := t.TempDir()
	outputPath := filepath.Join(directory, "envelope.json")
	outputsPath := filepath.Join(directory, "github-output")

	err := executeWorkerCommand(t, testWorkerDependencies(nil, io.ErrUnexpectedEOF), "state", "measure", "--run-id=43", "--run-repository=clwsgruk/snapforge",
		"--output="+outputPath, "--github-output="+outputsPath)
	if err == nil {
		t.Fatal("measure hid the collection failure")
	}

	data, readErr := os.ReadFile(outputPath)
	if readErr != nil {
		t.Fatalf("read measure envelope: %v", readErr)
	}

	envelope, decodeErr := operation.Decode(data)
	if decodeErr != nil {
		t.Fatalf("decode measure envelope: %v", decodeErr)
	}

	if envelope.OperationID != "op-measure-43" || envelope.Kind != operation.KindMeasure || envelope.Outcome != operation.OutcomeWorkerError || envelope.Measure != nil {
		t.Fatalf("measure failure envelope = %+v", envelope)
	}

	outputs, readErr := os.ReadFile(outputsPath)
	if readErr != nil {
		t.Fatalf("read measure outputs: %v", readErr)
	}

	if !strings.Contains(string(outputs), "event-id="+envelope.EventID+"\n") || !strings.Contains(string(outputs), "payload-digest="+operation.PayloadDigest(data)+"\n") {
		t.Fatalf("measure outputs = %s", outputs)
	}
}

func TestMeasureEnvelopeIncludesGrowthAndThresholdInputs(t *testing.T) {
	t.Parallel()

	run := operation.Run{Repository: "clwsgruk/snapforge", Workflow: "measure.yml", ID: 43, Attempt: 2}
	result := databranch.MeasureResult{Measure: operation.Measure{
		HeadSHA:   strings.Repeat("a", 40),
		TreeBytes: 100, DashboardBytes: operation.SnapshotThresholdBytes + 1, ReachableHistoryBytes: operation.HistoryThresholdBytes + 1,
		WeeklyGrowthBytes: 50, FileCount: 1, CommitCount: 2, SnapshotFetchMilliseconds: 25,
	}}

	envelope := databranch.MeasurementEnvelope(run, result, nil, time.Date(2026, 11, 30, 12, 0, 0, 0, time.UTC))
	if err := envelope.Validate(); err != nil {
		t.Fatalf("Validate(): %v", err)
	}

	if envelope.Measure == nil || envelope.Measure.HeadSHA != result.Measure.HeadSHA || envelope.Measure.WeeklyGrowthBytes != 50 || !envelope.Measure.SnapshotOverThreshold() || !envelope.Measure.HistoryOverThreshold() {
		t.Fatalf("measure envelope = %+v", envelope)
	}

	outputs := measureOutputs(result, envelope)
	if outputs["snapshot-over-limit"] != "true" || outputs["history-over-limit"] != "true" || outputs["weekly-growth-bytes"] != "50" {
		t.Fatalf("measure outputs = %+v", outputs)
	}
}
