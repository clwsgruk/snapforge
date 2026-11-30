package main

import (
	"encoding/json"
	"os"
	"path/filepath"
	"testing"
	"time"

	"hegel.dev/go/hegel"

	"github.com/clwsgruk/snapforge/internal/features/dashboard/branch"
	"github.com/clwsgruk/snapforge/internal/features/remediation"
	"github.com/clwsgruk/snapforge/internal/harness"
	"github.com/clwsgruk/snapforge/internal/operation"
	"github.com/clwsgruk/snapforge/internal/snapshot"
)

func testRepairCommandRequest() repairCommandRequest {
	return repairCommandRequest{
		SchemaVersion: repairRequestSchemaVersion, OperationID: "op-repair-test",
		Run:            operation.Run{Repository: "clwsgruk/snapforge", Workflow: "repair.yml", ID: 42, Attempt: 1},
		Finding:        harness.Finding{ID: "finding-test", Repository: "snapcrafters/example", Summary: "Build failed"},
		Classification: harness.Classification{FindingID: "finding-test", Summary: "Source defect"},
		BaseSHA:        "0123456789abcdef0123456789abcdef01234567", FailedHeadSHA: "fedcba9876543210fedcba9876543210fedcba98",
	}
}

func TestRepairAdmissionBindsPendingOperationIdentity(t *testing.T) {
	hegel.Test(t, func(ht *hegel.T) {
		request := testRepairCommandRequest()
		request.RequestID = "req-" + hegel.Draw(ht, hegel.FromRegex(`[a-z0-9]{1,30}`, true))
		request.RepairIteration = hegel.Draw(ht, hegel.Integers[int](0, operation.MaxRepairIterations-1))
		request.Lineage.ParentOperationID = "op-repair-predecessor"
		pending := snapshot.Operation{
			ID: request.OperationID, Kind: operation.KindRepair, Status: operation.StatusPending,
			Subject: request.subject(), Lineage: request.Lineage, RequestID: request.RequestID,
			Budget: &snapshot.RepairBudget{UsedIterations: request.RepairIteration},
		}

		view := branch.View{Operations: []branch.Operation{{Operation: pending}}}
		if !hasPendingRepair(view, request) {
			ht.Fatal("matching operation was not admitted")
		}

		switch hegel.Draw(ht, hegel.Integers[int](0, 5)) {
		case 0:
			request.RequestID += "-old"
		case 1:
			request.Finding.ID += "-other"
		case 2:
			request.Finding.Repository = "example/other"
		case 3:
			request.RepairIteration++
		case 4:
			request.Lineage.RetryOf = "op-repair-other"
		case 5:
			view.Operations[0].Status = operation.StatusSucceeded
		}

		if hasPendingRepair(view, request) {
			ht.Fatal("mismatched or terminal operation admitted")
		}
	}, hegel.WithTestCases(40))
}

func TestRepairRequestRejectsUnknownFields(t *testing.T) {
	hegel.Test(t, func(ht *hegel.T) {
		request := testRepairCommandRequest()

		data, err := json.Marshal(request)
		if err != nil {
			ht.Fatalf("marshal request: %v", err)
		}

		var object map[string]any
		if err := json.Unmarshal(data, &object); err != nil {
			ht.Fatalf("prepare request object: %v", err)
		}

		object["unexpected_"+hegel.Draw(ht, hegel.FromRegex(`[a-z]{1,12}`, true))] = hegel.Draw(ht, hegel.Text().MaxSize(40))

		mutated, err := json.Marshal(object)
		if err != nil {
			ht.Fatalf("marshal mutated request: %v", err)
		}

		if _, err := decodeRepairCommandRequest(mutated); err == nil {
			ht.Fatal("repair request accepted an unknown field")
		}
	}, hegel.WithTestCases(40))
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
		"--workspace-root="+directory, "--agent-image=unused", "--agent-provider=http://provider/api/v1",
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

func TestThirdRejectionEnvelopeHasNoStagingCandidate(t *testing.T) {
	directory := t.TempDir()

	statsPath := filepath.Join(directory, "stats.json")
	if err := os.WriteFile(statsPath, []byte("{}\n"), 0o600); err != nil {
		t.Fatalf("write repair stats: %v", err)
	}

	result := remediation.RepairResult{
		Outcome: operation.OutcomeValidationExhausted, RepairIteration: operation.MaxRepairIterations,
		Reason: "github-workflow rejected candidate", StatsPath: statsPath,
		Attempts: make([]remediation.RepairAttempt, operation.MaxRepairIterations),
	}

	envelope, err := newRepairEnvelope(testRepairCommandRequest(), result, time.Date(2026, 11, 30, 12, 0, 0, 0, time.UTC))
	if err != nil {
		t.Fatalf("build exhausted envelope: %v", err)
	}

	if envelope.EligibleForStaging() || envelope.Status != operation.StatusFailed || !envelope.OperatorRetryAllowed {
		t.Fatalf("exhausted repair became stageable or was not visibly retryable: %#v", envelope)
	}

	for _, evidence := range envelope.Evidence {
		if evidence.Kind == "repair-candidate" {
			t.Fatal("exhausted repair contains candidate evidence")
		}
	}
}
