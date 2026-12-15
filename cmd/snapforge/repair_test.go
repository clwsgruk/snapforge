package main

import (
	"encoding/json"
	"errors"
	"os"
	"path/filepath"
	"strings"
	"testing"
	"time"

	"github.com/clwsgruk/snapforge/internal/observation"
	"github.com/clwsgruk/snapforge/internal/operation"
	"github.com/clwsgruk/snapforge/internal/repair"
	"github.com/clwsgruk/snapforge/internal/workerprocess"
)

func testRepairCommandRequest() repair.Request {
	return repair.Request{
		SchemaVersion: repair.RequestSchemaVersion, OperationID: "op-repair-test",
		Run:            operation.Run{Repository: "clwsgruk/snapforge", Workflow: operation.MonitorWorkflow, ID: 42, Attempt: 1},
		Finding:        observation.Finding{ID: "finding-test", Repository: "snapcrafters/example", Summary: "Build failed"},
		Classification: observation.Classification{FindingID: "finding-test", Summary: "Source defect"},
		BaseSHA:        "0123456789abcdef0123456789abcdef01234567", FailedHeadSHA: "fedcba9876543210fedcba9876543210fedcba98",
	}
}

func TestInlineRepairRun(t *testing.T) {
	const repo = "owner/controller"
	t.Setenv("GITHUB_REPOSITORY", repo)
	t.Setenv("GITHUB_RUN_ID", "42")
	t.Setenv("GITHUB_RUN_ATTEMPT", "2")

	for _, workflow := range []string{"decision.yml", operation.MonitorWorkflow} {
		t.Setenv("GITHUB_WORKFLOW_REF", repo+"/.github/workflows/"+workflow+"@refs/heads/main")

		want := operation.Run{Repository: repo, Workflow: workflow, ID: 42, Attempt: 2}
		if got, err := inlineRepairRun(); err != nil || got != want {
			t.Fatalf("inline repair = %+v, %v", got, err)
		}
	}

	for _, ref := range []string{"", repo + "/.github/workflows/decision.yml@refs/heads/other", "other/controller/.github/workflows/decision.yml@refs/heads/main", repo + "/.github/workflows/repair.yml@refs/heads/main"} {
		t.Setenv("GITHUB_WORKFLOW_REF", ref)

		if _, err := inlineRepairRun(); !errors.Is(err, repair.ErrInvalidReservation) {
			t.Fatalf("ref %q: %v", ref, err)
		}
	}

	t.Setenv("GITHUB_WORKFLOW_REF", repo+"/.github/workflows/decision.yml@refs/heads/main")
	t.Setenv("GITHUB_RUN_ATTEMPT", "bad")

	if _, err := inlineRepairRun(); err == nil {
		t.Fatal("accepted malformed attempt")
	}
}

func TestRepairNormalizeAccountsForMalformedWorkerOutput(t *testing.T) {
	dir := t.TempDir()
	request := testRepairCommandRequest()
	request.Run.Attempt = 2

	data, err := json.Marshal(request)
	if err != nil {
		t.Fatal(err)
	}

	if err := workerprocess.WriteFile(filepath.Join(dir, "private", "repair-request.json"), data); err != nil {
		t.Fatal(err)
	}

	if err := workerprocess.WriteFile(filepath.Join(dir, "private", "envelope-raw.json"), []byte(`{"outcome":`)); err != nil {
		t.Fatal(err)
	}

	outputs := filepath.Join(dir, "outputs")
	if err := executeWorkerCommand(t, testWorkerDependencies(nil, nil), "repair", "normalize", "--work-dir", dir, "--github-output", outputs, "--step-outcome=failure"); err != nil {
		t.Fatal(err)
	}

	data, err = os.ReadFile(filepath.Join(dir, "result", "envelope.json"))
	if err != nil {
		t.Fatal(err)
	}

	event, err := operation.Decode(data)
	if err != nil || event.Outcome != operation.OutcomeWorkerError || event.Status != operation.StatusFailed || event.Run == nil || *event.Run != request.Run {
		t.Fatalf("normalized error = %+v, %v", event, err)
	}

	want := "event-id=" + event.EventID + "\noutcome=worker-error\npayload-digest=" + operation.PayloadDigest(data) + "\nrun-attempt=2\n"
	if got, err := os.ReadFile(outputs); err != nil || string(got) != want {
		t.Fatalf("handoff %q, %v", got, err)
	}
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

	outputs := filepath.Join(workDir, "outputs")
	if err := executeWorkerCommand(t, dependencies, "repair", "normalize", "--work-dir", workDir,
		"--github-output", outputs, "--step-outcome", "success"); err != nil {
		t.Fatalf("normalize exhausted-budget result: %v", err)
	}

	data, err := os.ReadFile(filepath.Join(workDir, "result", "envelope.json"))
	if err != nil {
		t.Fatalf("read public envelope: %v", err)
	}

	handoff, err := os.ReadFile(outputs)
	if err != nil || !strings.Contains(string(handoff), "payload-digest="+operation.PayloadDigest(data)+"\n") {
		t.Fatalf("unexpected repair handoff %q, error=%v", handoff, err)
	}

	envelope, err := operation.Decode(data)
	if err != nil || envelope.Outcome != operation.OutcomeTimeBudgetExhausted || envelope.OperationID != request.OperationID {
		t.Fatalf("unexpected normalized envelope: %#v, %v", envelope, err)
	}
}

func TestRepairRunSelectsPredecessorOnlyForRevisions(t *testing.T) {
	for _, tc := range []struct {
		name      string
		iteration int
		retryOf   string
		flags     []string
		wantError string
	}{
		{name: "new repair"},
		{name: "fresh retry", retryOf: "op-repair-previous"},
		{name: "admitted revision", iteration: 1},
		{name: "revision override", iteration: 2, flags: []string{"--revision-patch", "verified.patch"}},
		{name: "patch on first repair", flags: []string{"--revision-patch", "unused.patch"}, wantError: "a previous patch was supplied for a fresh repair"},
		{name: "empty revision override", iteration: 1, flags: []string{"--revision-patch="}, wantError: "the revision requires a verified patch from the preceding repair"},
	} {
		t.Run(tc.name, func(t *testing.T) {
			workDir := t.TempDir()
			paths := repairPaths(workDir)
			request := testRepairCommandRequest()
			request.RepairIteration = tc.iteration
			request.Lineage.RetryOf = tc.retryOf

			data, err := json.Marshal(request)
			if err != nil {
				t.Fatal(err)
			}

			if err := workerprocess.WriteFile(paths.request, data); err != nil {
				t.Fatal(err)
			}

			args := append([]string{"repair", "run", "--work-dir", workDir, "--agent-image", "unused", "--time-budget", "5m"}, tc.flags...)
			deps := testWorkerDependencies(nil, nil)
			runErr := executeWorkerCommand(t, deps, args...)
			want := operation.OutcomeTimeBudgetExhausted

			step := "success"
			if tc.wantError != "" {
				want, step = operation.OutcomeWorkerError, "failure"

				if runErr == nil || !strings.Contains(runErr.Error(), tc.wantError) {
					t.Fatalf("unexpected worker error: %v", runErr)
				}
			} else if runErr != nil {
				t.Fatal(runErr)
			}

			if err := executeWorkerCommand(t, deps, "repair", "normalize", "--work-dir", workDir, "--step-outcome", step); err != nil {
				t.Fatal(err)
			}

			data, err = os.ReadFile(filepath.Join(paths.result, "envelope.json"))
			if err != nil {
				t.Fatal(err)
			}

			record, err := operation.Decode(data)
			if err != nil || record.Outcome != want || record.RepairIteration != tc.iteration || !strings.Contains(record.Reason, tc.wantError) {
				t.Fatalf("published outcome = %s, iteration = %d, reason = %q, error = %v", record.Outcome, record.RepairIteration, record.Reason, err)
			}
		})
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

	err = executeWorkerCommand(t, dependencies, "repair", "run", "--request="+requestPath, "--output="+outputPath,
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

func TestRepairNormalizeReportsImageBuildAndKeyFailures(t *testing.T) {
	for _, test := range []struct {
		name, imageOutcome, keyOutcome, keyStatus, reason string
		outcome                                           operation.Outcome
	}{
		{"image build failed", "failure", "skipped", "", "The repair agent setup did not complete.", operation.OutcomeWorkerError},
		{"provider key missing", "success", "success", "missing", "The repair-agent environment did not supply an OpenRouter key.", operation.OutcomeProviderKeyMissing},
		{"worker failed", "success", "success", "ready", "", operation.OutcomeWorkerError},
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

			data, err = os.ReadFile(filepath.Join(workDir, "result", "envelope.json"))
			if err != nil {
				t.Fatalf("read envelope: %v", err)
			}

			envelope, err := operation.Decode(data)
			if err != nil || envelope.Outcome != test.outcome || envelope.RepairIteration != request.RepairIteration ||
				!envelope.OperatorRetryAllowed || len(envelope.Evidence) != 0 {
				t.Fatalf("setup failure envelope = %+v, error=%v", envelope, err)
			}

			if test.reason != "" && envelope.Reason != test.reason {
				t.Errorf("setup diagnostic = %q, want %q", envelope.Reason, test.reason)
			}
		})
	}
}
