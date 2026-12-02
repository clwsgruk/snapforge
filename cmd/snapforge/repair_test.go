package main

import (
	"bytes"
	"encoding/json"
	"os"
	"path/filepath"
	"slices"
	"strings"
	"testing"
	"time"

	"hegel.dev/go/hegel"

	"github.com/clwsgruk/snapforge/internal/observation"
	"github.com/clwsgruk/snapforge/internal/operation"
	"github.com/clwsgruk/snapforge/internal/repair"
	"github.com/clwsgruk/snapforge/internal/workerprocess"
)

func testRepairCommandRequest() repair.Request {
	return repair.Request{
		SchemaVersion: repair.RequestSchemaVersion, OperationID: "op-repair-test",
		Run:            operation.Run{Repository: "clwsgruk/snapforge", Workflow: "repair.yml", ID: 42, Attempt: 1},
		Finding:        observation.Finding{ID: "finding-test", Repository: "snapcrafters/example", Summary: "Build failed"},
		Classification: observation.Classification{FindingID: "finding-test", Summary: "Source defect"},
		BaseSHA:        "0123456789abcdef0123456789abcdef01234567", FailedHeadSHA: "fedcba9876543210fedcba9876543210fedcba98",
	}
}

func TestRepairNormalizeAccountsForMalformedWorkerOutput(t *testing.T) {
	hegel.Test(t, func(ht *hegel.T) {
		directory := t.TempDir()

		requestData, err := json.Marshal(testRepairCommandRequest())
		if err != nil {
			ht.Fatalf("marshal request: %v", err)
		}

		requestPath := filepath.Join(directory, "request.json")
		inputPath := filepath.Join(directory, "raw.json")
		outputPath := filepath.Join(directory, "envelope.json")

		if err := os.WriteFile(requestPath, requestData, 0o600); err != nil {
			ht.Fatalf("write request: %v", err)
		}

		if err := os.WriteFile(inputPath, []byte(hegel.Draw(ht, hegel.Text().MaxSize(2000))), 0o600); err != nil {
			ht.Fatalf("write malformed worker output: %v", err)
		}

		err = executeWorkerCommand(t, testWorkerDependencies(nil, nil), "repair", "--normalize",
			"--request="+requestPath, "--input="+inputPath, "--output="+outputPath, "--step-outcome=failure")
		if err != nil {
			ht.Fatalf("normalize malformed repair: %v", err)
		}

		data, err := os.ReadFile(outputPath)
		if err != nil {
			ht.Fatalf("read normalized repair: %v", err)
		}

		envelope, err := operation.Decode(data)
		if err != nil || envelope.Outcome != operation.OutcomeWorkerError || envelope.Status != operation.StatusFailed {
			ht.Fatalf("unexpected normalized envelope: %#v, %v", envelope, err)
		}
	}, hegel.WithTestCases(30))
}

func TestRepairCommandPhasesShareWorkDirectory(t *testing.T) {
	workDir := t.TempDir()
	request := testRepairCommandRequest()

	requestData, err := json.Marshal(request)
	if err != nil {
		t.Fatalf("marshal request: %v", err)
	}

	requestPath := filepath.Join(workDir, "private", "repair-request.json")
	if err := workerprocess.WriteFile(requestPath, requestData); err != nil {
		t.Fatalf("write request: %v", err)
	}

	now := time.Date(2026, 12, 1, 12, 0, 0, 0, time.UTC)
	dependencies := testWorkerDependencies(nil, nil)
	dependencies.now = func() time.Time { return now }

	t.Setenv("AGENT_IMAGE", "unused")

	if err := executeWorkerCommand(t, dependencies, "repair", "run", "--work-dir", workDir,
		"--time-budget", "5m"); err != nil {
		t.Fatalf("write exhausted-budget result: %v", err)
	}

	rawPath := filepath.Join(workDir, "private", "envelope-raw.json")
	if _, err := os.Stat(rawPath); err != nil {
		t.Fatalf("read private result: %v", err)
	}

	if err := executeWorkerCommand(t, dependencies, "repair", "normalize", "--work-dir", workDir, "--step-outcome", "success"); err != nil {
		t.Fatalf("normalize exhausted-budget result: %v", err)
	}

	data, err := os.ReadFile(filepath.Join(workDir, "public", "envelope.json"))
	if err != nil {
		t.Fatalf("read public envelope: %v", err)
	}

	envelope, err := operation.Decode(data)
	if err != nil || envelope.Outcome != operation.OutcomeTimeBudgetExhausted || envelope.OperationID != request.OperationID {
		t.Fatalf("unexpected normalized envelope: %#v, %v", envelope, err)
	}
}

func TestRepairEndsBeforeCheckoutWithoutTimeForValidation(t *testing.T) {
	directory := t.TempDir()
	requestPath, outputPath := filepath.Join(directory, "request.json"), filepath.Join(directory, "result.json")
	request := testRepairCommandRequest()

	data, err := json.Marshal(request)
	if err != nil {
		t.Fatalf("encode repair request: %v", err)
	}

	if err := os.WriteFile(requestPath, data, 0o600); err != nil {
		t.Fatalf("write repair request: %v", err)
	}

	if err := os.Mkdir(filepath.Join(directory, request.OperationID), 0o700); err != nil {
		t.Fatalf("seed checkout conflict: %v", err)
	}

	now := time.Now()
	dependencies := testWorkerDependencies(nil, nil)
	dependencies.now = func() time.Time { return now }

	err = executeWorkerCommand(t, dependencies, "repair", "--request="+requestPath, "--output="+outputPath,
		"--workspace-root="+directory, "--agent-image=unused",
		"--deadline="+now.Add(5*time.Minute).UTC().Format(time.RFC3339), "--validation-reserve=45m")
	if err != nil {
		t.Fatalf("wait for budget-exhaustion result: %v", err)
	}

	data, err = os.ReadFile(outputPath)
	if err != nil {
		t.Fatalf("read budget-exhaustion result: %v", err)
	}

	envelope, err := operation.Decode(data)
	if err != nil || envelope.Outcome != operation.OutcomeTimeBudgetExhausted || envelope.EligibleForStaging() {
		t.Fatalf("repair did not stop before checkout: %#v, %v", envelope, err)
	}
}

func TestPrepareRepairKeepsSetupWithinDeadline(t *testing.T) {
	workDir := t.TempDir()
	draft := testRepairCommandRequest()
	dependencies := testWorkerDependencies(nil, nil)
	dependencies.now = func() time.Time { return time.Date(2026, 12, 1, 12, 30, 0, 0, time.UTC) }
	outputPath := filepath.Join(workDir, "outputs")

	t.Setenv("GITHUB_OUTPUT", outputPath)
	t.Setenv("GITHUB_RUN_ID", "42")
	t.Setenv("GITHUB_RUN_ATTEMPT", "3")
	t.Setenv("GITHUB_REPOSITORY", draft.Run.Repository)

	err := executeWorkerCommand(t, dependencies, "repair", "prepare",
		"--operation-id", draft.OperationID, "--target-repository", draft.Finding.Repository,
		"--finding-id", draft.Finding.ID, "--classification-evidence-json", `["failed step"]`,
		"--started-at", "2026-12-01T12:00:00Z", "--time-budget-minutes", "60",
		"--validation-reserve-minutes", "30", "--work-dir", workDir)
	if err != nil {
		t.Fatalf("prepare repair from workflow dispatch: %v", err)
	}

	request, err := repair.ReadWorkerRequest(filepath.Join(workDir, "private", "repair-request.json"))
	if err != nil || request.Run.Attempt != 3 || request.OperationID != draft.OperationID ||
		request.RequestID != "" || request.Lineage != (operation.Lineage{}) ||
		!slices.Equal(request.Classification.Evidence, []string{"failed step"}) {
		t.Fatalf("unexpected repair request %#v: %v", request, err)
	}

	outputs, err := os.ReadFile(outputPath)
	if err != nil || string(outputs) != "deadline=2026-12-01T13:00:00Z\nvalidation-reserve=30m0s\n" {
		t.Fatalf("unexpected repair preparation outputs %q: %v", outputs, err)
	}
}

func TestRepairNormalizeAndFinalizePublishWorkerOutcome(t *testing.T) {
	workDir := t.TempDir()
	paths := repairPaths(workDir)

	raw, err := json.Marshal(testRepairCommandRequest())
	if err != nil {
		t.Fatalf("encode repair request: %v", err)
	}

	if err := workerprocess.WriteFile(paths.request, raw); err != nil {
		t.Fatalf("write repair request: %v", err)
	}

	normalizedOutputs := filepath.Join(workDir, "normalize-outputs")
	if err := executeWorkerCommand(t, testWorkerDependencies(nil, nil), "repair", "normalize",
		"--work-dir", workDir, "--step-outcome", "failure", "--output", paths.normalized, "--github-output", normalizedOutputs); err != nil {
		t.Fatalf("normalize repair result: %v", err)
	}

	finalizedOutputs := filepath.Join(workDir, "finalize-outputs")
	if err := executeWorkerCommand(t, testWorkerDependencies(nil, nil), "repair", "finalize",
		"--work-dir", workDir, "--github-output", finalizedOutputs); err != nil {
		t.Fatalf("finalize repair result: %v", err)
	}

	normalized, err := os.ReadFile(paths.normalized)
	if err != nil {
		t.Fatalf("read normalized envelope: %v", err)
	}

	finalized, err := os.ReadFile(paths.envelope)
	if err != nil || !bytes.Equal(normalized, finalized) {
		t.Fatalf("finalization changed an envelope without evidence: %v", err)
	}

	outputs, err := os.ReadFile(finalizedOutputs)
	if err != nil || !strings.Contains(string(outputs), "outcome=worker-error\nrun-attempt=1\n") {
		t.Fatalf("unexpected finalized outputs %q: %v", outputs, err)
	}
}

func TestRepairNormalizeReportsImagePullAndKeyFailures(t *testing.T) {
	for _, test := range []struct {
		name, imageOutcome, keyOutcome, keyStatus string
		outcome                                   operation.Outcome
	}{
		{"image pull failed", "failure", "skipped", "", operation.OutcomeAgentImagePullFailed},
		{"provider key missing", "success", "success", "missing", operation.OutcomeProviderKeyMissing},
		{"worker failed", "success", "success", "ready", operation.OutcomeWorkerError},
	} {
		t.Run(test.name, func(t *testing.T) {
			workDir := t.TempDir()
			request := testRepairCommandRequest()

			data, err := json.Marshal(request)
			if err != nil {
				t.Fatalf("marshal request: %v", err)
			}

			if err := workerprocess.WriteFile(filepath.Join(workDir, "private", "repair-request.json"), data); err != nil {
				t.Fatalf("write request: %v", err)
			}

			if err := executeWorkerCommand(t, testWorkerDependencies(nil, nil), "repair", "normalize",
				"--work-dir", workDir, "--step-outcome", "skipped", "--agent-image-outcome", test.imageOutcome,
				"--agent-credential-outcome", test.keyOutcome, "--agent-credential-status", test.keyStatus); err != nil {
				t.Fatalf("normalize failed setup: %v", err)
			}

			data, err = os.ReadFile(filepath.Join(workDir, "public", "envelope.json"))
			if err != nil {
				t.Fatalf("read envelope: %v", err)
			}

			envelope, err := operation.Decode(data)
			if err != nil || envelope.Outcome != test.outcome || envelope.RepairIteration != request.RepairIteration ||
				!envelope.OperatorRetryAllowed || len(envelope.Evidence) != 0 {
				t.Fatalf("setup failure envelope = %+v, error=%v", envelope, err)
			}
		})
	}
}
