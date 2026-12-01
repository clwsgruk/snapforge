package main

import (
	"encoding/json"
	"errors"
	"os"
	"path/filepath"
	"strings"
	"testing"
	"time"

	"hegel.dev/go/hegel"

	"github.com/clwsgruk/snapforge/internal/features/remediation"
	"github.com/clwsgruk/snapforge/internal/features/validation"
	"github.com/clwsgruk/snapforge/internal/observation"
	"github.com/clwsgruk/snapforge/internal/operation"
	"github.com/clwsgruk/snapforge/internal/snapshot"
)

func testRepairCommandRequest() repairCommandRequest {
	return repairCommandRequest{
		SchemaVersion: repairRequestSchemaVersion, OperationID: "op-repair-test",
		Run:            operation.Run{Repository: "clwsgruk/snapforge", Workflow: "repair.yml", ID: 42, Attempt: 1},
		Finding:        observation.Finding{ID: "finding-test", Repository: "snapcrafters/example", Summary: "Build failed"},
		Classification: observation.Classification{FindingID: "finding-test", Summary: "Source defect"},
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

		dashboard := snapshot.Dashboard{Operations: []snapshot.Operation{pending}}
		if !hasPendingRepair(dashboard, request) {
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
			dashboard.Operations[0].Status = operation.StatusSucceeded
		}

		if hasPendingRepair(dashboard, request) {
			ht.Fatal("mismatched or terminal operation admitted")
		}
	}, hegel.WithTestCases(40))
}

func TestRepairAdmissionRejectsDispatchedSourceOverride(t *testing.T) {
	hegel.Test(t, func(ht *hegel.T) {
		request := testRepairCommandRequest()
		request.BaseSHA, request.FailedHeadSHA = "", ""

		sha := hegel.Draw(ht, hegel.FromRegex(`[a-f0-9]{40}`, true))
		switch hegel.Draw(ht, hegel.Integers[int](0, 2)) {
		case 0:
			request.BaseSHA = sha
		case 1:
			request.FailedHeadSHA = sha
		case 2:
			request.WorkflowPath = ".github/workflows/different.yml"
		}

		if err := admitRepair(t.Context(), request, "", "", time.Now()); !errors.Is(err, errInvalidRepairReservation) {
			ht.Fatalf("dispatched source override was not refused before GitHub access: %v", err)
		}
	}, hegel.WithTestCases(20))
}

func TestAutomaticRepairBindsExactObservationAndLatestClassification(t *testing.T) {
	hegel.Test(t, func(ht *hegel.T) {
		request := testRepairCommandRequest()
		head := hegel.Draw(ht, hegel.FromRegex(`[a-f0-9]{40}`, true))
		run := observation.WorkflowRun{
			Repository: request.Finding.Repository, ID: 88, Attempt: 5,
			HeadSHA: head, WorkflowKind: "native", Path: ".github/workflows/test.yml",
		}
		finding := request.Finding
		finding.Kind, finding.SourceURL, finding.Fingerprint = "failed-run", run.AttemptURL(), "failed-run:native:"+head
		finding.Status, finding.ObservationRef = observation.FindingOpen, "scan:scan-4:batch-0001:"+finding.Repository
		previous := observation.Classification{
			FindingID: finding.ID, Repository: finding.Repository, Authoritative: true,
			Disposition: observation.NonTransient, CreatedAt: time.Now(),
		}
		finding.LastSeenAt = previous.CreatedAt
		dashboard := snapshot.Dashboard{
			Findings: []observation.Finding{finding}, Classifications: []observation.Classification{previous},
			LastScan: &snapshot.Scan{ID: "scan-4", Status: snapshot.ScanComplete},
			Coverage: []snapshot.RepositoryCoverage{{Repository: finding.Repository, ScanID: "scan-4", CollectedAt: previous.CreatedAt}},
		}

		dashboard.Observations.FailedRuns = []observation.WorkflowRun{run}
		if err := bindRepairFinding(&request, dashboard); err != nil || !hasCurrentRepairCoverage(dashboard, finding) {
			ht.Fatalf("current classification was not eligible: %v", err)
		}

		if err := bindRepairObservation(&request, dashboard); err != nil || request.FailedHeadSHA != head || request.WorkflowPath != run.Path {
			ht.Fatalf("exact observation was not bound: %v", err)
		}

		dashboard.Observations.FailedRuns[0].Attempt++
		if err := bindRepairObservation(&request, dashboard); err == nil {
			ht.Fatal("a different observed attempt was admitted")
		}

		dashboard.LastScan.ID = "scan-5"
		if hasCurrentRepairCoverage(dashboard, finding) {
			ht.Fatal("older scan coverage remained eligible")
		}

		dashboard.LastScan.ID = "scan-4"

		dashboard.Coverage[0].Stale = true
		if hasCurrentRepairCoverage(dashboard, finding) {
			ht.Fatal("stale coverage remained eligible")
		}

		newer := previous
		newer.CreatedAt = previous.CreatedAt.Add(time.Second)
		newer.Authoritative = hegel.Draw(ht, hegel.Booleans())

		newer.Disposition = observation.Transient
		if !newer.Authoritative {
			newer.Disposition = observation.NonTransient
		}

		dashboard.Classifications = append(dashboard.Classifications, newer)
		if err := bindRepairFinding(&request, dashboard); err == nil {
			ht.Fatal("kept an older source-defect classification over the latest revision")
		}
	}, hegel.WithTestCases(20))
}

func TestRepairArtifactIdentityIncludesTheActionsAttempt(t *testing.T) {
	hegel.Test(t, func(ht *hegel.T) {
		id := hegel.Draw(ht, hegel.FromRegex(`[a-z0-9]{1,100}`, true))
		run := operation.Run{ID: hegel.Draw(ht, hegel.Integers[int64](1, 5_000_000_000)), Attempt: hegel.Draw(ht, hegel.Integers[int](1, 100))}
		first := repairEvidenceName("repair-candidate", id, run)

		run.Attempt++
		if repairEvidenceName("repair-candidate", id, run) == first {
			ht.Fatal("distinct Actions attempts would publish the same artifact name")
		}
	}, hegel.WithTestCases(20))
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

func TestRepairCommandPhasesShareWorkDirectory(t *testing.T) {
	workDir := t.TempDir()
	request := testRepairCommandRequest()

	requestData, err := json.Marshal(request)
	if err != nil {
		t.Fatalf("marshal request: %v", err)
	}

	requestPath := filepath.Join(workDir, "private", "repair-request.json")
	if err := writeWorkerFile(requestPath, requestData); err != nil {
		t.Fatalf("write request: %v", err)
	}

	now := time.Date(2026, 12, 1, 12, 0, 0, 0, time.UTC)
	dependencies := testWorkerDependencies(nil, nil)
	dependencies.now = func() time.Time { return now }

	t.Setenv("AGENT_IMAGE", "unused")

	if err := executeWorkerCommand(t, dependencies, "repair", "run", "--work-dir", workDir,
		"--agent-provider", "http://provider/api/v1", "--time-budget", "5m"); err != nil {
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

	now := time.Date(2026, 11, 30, 12, 0, 0, 0, time.UTC)
	result := remediation.RepairResult{
		Outcome: operation.OutcomeValidationExhausted, RepairIteration: operation.MaxRepairIterations,
		Reason: "github-workflow rejected candidate", StatsPath: statsPath,
	}

	for iteration := range operation.MaxRepairIterations {
		result.Attempts = append(result.Attempts, remediation.RepairAttempt{
			Iteration: iteration + 1, Status: "rejected", StartedAt: now.Add(-time.Minute), CompletedAt: now.Add(-time.Minute),
			Agent:       operation.RepairAgentStats{Model: "openrouter/example", InputTokens: 32, RunnerSeconds: 1},
			PatchDigest: "sha256:" + strings.Repeat("a", 64),
			Validators:  []validation.ValidatorStats{{ValidatorID: "github-workflow", Status: "failed"}},
		})
	}

	envelope, err := newRepairEnvelope(testRepairCommandRequest(), result, now)
	if err != nil {
		t.Fatalf("build exhausted envelope: %v", err)
	}

	if envelope.EligibleForStaging() || envelope.Status != operation.StatusFailed || !envelope.OperatorRetryAllowed ||
		len(envelope.RepairAttempts) != operation.MaxRepairIterations || envelope.RepairAttempts[0].Outcome != operation.RepairAttemptRejected {
		t.Fatalf("exhausted repair became stageable or was not visibly retryable: %#v", envelope)
	}

	for _, evidence := range envelope.Evidence {
		if evidence.Kind == "repair-candidate" {
			t.Fatal("exhausted repair contains candidate evidence")
		}
	}
}
