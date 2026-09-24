package maintenance

import (
	"context"
	"log/slog"
	"path/filepath"
	"strings"
	"testing"
	"time"

	"github.com/clwsgruk/snapforge/internal/artifact"
	"github.com/clwsgruk/snapforge/internal/execution"
	"github.com/clwsgruk/snapforge/internal/features/remediation"
	"github.com/clwsgruk/snapforge/internal/features/triage"
	"github.com/clwsgruk/snapforge/internal/features/validation"
	"github.com/clwsgruk/snapforge/internal/harness"
	"github.com/clwsgruk/snapforge/internal/state"
	"github.com/dbos-inc/dbos-transact-golang/dbos"
)

type retryFixture struct{ service *Service }

func (f retryFixture) run(ctx dbos.Context, input remediationInput) (string, error) {
	_, err := dbos.RunAsStep(ctx, func(context.Context) (classificationAssessment, error) {
		return classificationAssessment{
			Classification: input.Classification,
			Signal:         triage.Signal{Validation: input.RequiredValidators},
			WorkflowPath:   input.WorkflowPath,
		}, nil
	}, dbos.WithStepName("classify-finding"))
	if err != nil {
		return "", err
	}

	attributes, err := execution.Attributes(input.Finding.Repository, "remediation", input.Finding.ID)
	if err != nil {
		return "", err
	}

	childID := remediationExecutionID(input.Finding.ID, input.Classification.ID)

	handle, err := dbos.RunWorkflow(ctx, f.service.remediationWorkflow, input,
		dbos.WithWorkflowID(childID), dbos.WithWorkflowAttributes(attributes))
	if err != nil {
		return "", err
	}

	_, err = handle.GetResult(dbos.WithHandleTimeout(time.Minute))

	return childID, err
}

func TestRetryRemediationCarriesEvidenceAndIsIdempotent(t *testing.T) {
	root := t.TempDir()

	store, err := state.New(root)
	if err != nil {
		t.Fatalf("open state: %v", err)
	}

	t.Cleanup(func() { _ = store.Close() })
	engine := newTestEngine(t, execution.Config{DatabasePath: store.Path(), ApplicationVersion: "remediation-retry-test"})

	blobs, err := artifact.New(filepath.Join(root, "artifacts"), store, 1<<20)
	if err != nil {
		t.Fatalf("open artifacts: %v", err)
	}

	repair := &feedbackRemediator{root: root}

	validators, err := validation.New(&feedbackValidator{})
	if err != nil {
		t.Fatalf("register validator: %v", err)
	}

	stager := &writePolicyStager{}

	service, err := New(Config{
		WritesEnabled: true, NotificationUser: "operator", Artifacts: blobs,
		Remediators: []remediation.Remediator{repair}, Validators: validators, Stager: stager,
	}, Dependencies{Engine: engine, Store: store, Gateway: fakeGateway{}, Logger: slog.New(slog.DiscardHandler)})
	if err != nil {
		t.Fatalf("new service: %v", err)
	}

	dbos.RegisterWorkflow(engine.Context(), (retryFixture{service}).run, dbos.WithWorkflowName("test.retry-source"))

	if err = engine.Launch(); err != nil {
		t.Fatalf("launch engine: %v", err)
	}

	finding := harness.Finding{
		ID: "finding", Repository: "snapcrafters/example", Kind: "failed-run", Fingerprint: "failure",
		Status: harness.FindingOpen, Summary: "Build failed", ObservationRef: "db://documents/1",
	}
	if err = store.UpsertFinding(t.Context(), finding); err != nil {
		t.Fatalf("store finding: %v", err)
	}

	classification := harness.Classification{
		ID: "classification", FindingID: finding.ID, Repository: finding.Repository,
		ClassifierID: "test", Disposition: harness.NonTransient, Authoritative: true, Confidence: 1,
	}
	if err = store.AddClassification(t.Context(), classification); err != nil {
		t.Fatalf("store classification: %v", err)
	}

	input := remediationInput{Finding: finding, Classification: classification, Attempt: 1, WorkflowPath: ".github/workflows/release.yml"}

	attributes, err := execution.Attributes(finding.Repository, "finding", finding.ID)
	if err != nil {
		t.Fatalf("finding attributes: %v", err)
	}

	origin, err := dbos.RunWorkflow(engine.Context(), (retryFixture{service}).run, input,
		dbos.WithWorkflowID("finding-run"), dbos.WithWorkflowAttributes(attributes))
	if err != nil {
		t.Fatalf("start source: %v", err)
	}

	sourceID, err := origin.GetResult(dbos.WithHandleTimeout(time.Minute))
	if err != nil {
		t.Fatalf("complete source: %v", err)
	}

	retryID, err := service.RetryRemediation(sourceID, "Avoid extension dependency cycles.", "operator")
	if err != nil {
		t.Fatalf("retry remediation: %v", err)
	}

	if retryID != remediationRetryID(sourceID) {
		t.Fatalf("retry ID = %q", retryID)
	}

	again, err := service.RetryRemediation(sourceID, "different guidance", "operator")
	if err != nil || again != retryID {
		t.Fatalf("duplicate retry = %q, %v", again, err)
	}

	handle, err := dbos.RetrieveWorkflow[remediationResult](engine.Context(), retryID)
	if err != nil {
		t.Fatalf("retrieve retry: %v", err)
	}

	result, err := handle.GetResult(dbos.WithHandleTimeout(time.Minute))
	if err != nil || result.Outcome != "validation-failed" {
		t.Fatalf("retry result = %+v, %v", result, err)
	}

	detail, err := engine.Detail(retryID)
	if err != nil || detail.RetryOf != sourceID || detail.ParentID != "" {
		t.Fatalf("retry detail = %+v, %v", detail, err)
	}

	repair.mu.Lock()
	inputs := append([]remediation.Input(nil), repair.inputs...)
	repair.mu.Unlock()

	if len(inputs) != 6 || inputs[3].ExecutionID == inputs[0].ExecutionID {
		t.Fatalf("agent inputs = %+v", inputs)
	}

	for _, text := range []string{"original repair patch", "paths filter is not available", "Avoid extension dependency cycles"} {
		if !strings.Contains(inputs[3].Guidance, text) {
			t.Errorf("retry guidance omits %q", text)
		}
	}

	if stager.stages.Load() != 0 {
		t.Fatalf("stages = %d, want none", stager.stages.Load())
	}

	second, err := service.RetryRemediation(retryID, "Try a different part order.", "operator")
	if err != nil || second == retryID {
		t.Fatalf("second batch = %q, %v", second, err)
	}

	secondHandle, err := dbos.RetrieveWorkflow[remediationResult](engine.Context(), second)
	if err != nil {
		t.Fatalf("retrieve second batch: %v", err)
	}

	if result, err = secondHandle.GetResult(dbos.WithHandleTimeout(time.Minute)); err != nil || result.Outcome != "validation-failed" {
		t.Fatalf("second batch result = %+v, %v", result, err)
	}

	secondDetail, err := engine.Detail(second)
	if err != nil || secondDetail.RetryOf != retryID {
		t.Fatalf("second batch lineage = %+v, %v", secondDetail, err)
	}

	repair.mu.Lock()
	repair.failureCalls = map[int]bool{10: true, 11: true}
	repair.mu.Unlock()

	failedID, err := service.RetryRemediation(second, "", "operator")
	if err != nil {
		t.Fatalf("start runner-failed batch: %v", err)
	}

	failedHandle, err := dbos.RetrieveWorkflow[remediationResult](engine.Context(), failedID)
	if err != nil {
		t.Fatalf("retrieve runner-failed batch: %v", err)
	}

	failedResult, failedErr := failedHandle.GetResult(dbos.WithHandleTimeout(time.Minute))
	if failedErr == nil {
		repair.mu.Lock()
		failedInputs := append([]remediation.Input(nil), repair.inputs...)
		repair.mu.Unlock()
		t.Fatalf("runner-failed batch unexpectedly succeeded: %+v, agent calls %d", failedResult, len(failedInputs))
	}

	failedDetail, err := engine.Detail(failedID)
	if err != nil || !retryableRemediation(failedDetail) {
		t.Fatalf("runner-failed batch is not retryable: %+v, %v", failedDetail, err)
	}

	repair.mu.Lock()
	repair.failureCalls = nil
	repair.mu.Unlock()

	recoveredID, err := service.RetryRemediation(failedID, "Runner credentials restored.", "operator")
	if err != nil {
		t.Fatalf("continue after runner failure: %v", err)
	}

	recoveredHandle, err := dbos.RetrieveWorkflow[remediationResult](engine.Context(), recoveredID)
	if err != nil {
		t.Fatalf("retrieve recovered batch: %v", err)
	}

	if result, err = recoveredHandle.GetResult(dbos.WithHandleTimeout(time.Minute)); err != nil || result.Outcome != "validation-failed" {
		t.Fatalf("recovered batch result = %+v, %v", result, err)
	}

	repair.mu.Lock()
	inputs = append([]remediation.Input(nil), repair.inputs...)
	repair.mu.Unlock()

	for _, text := range []string{"original repair patch", "paths filter is not available", "Runner credentials restored."} {
		if !strings.Contains(inputs[11].Guidance, text) {
			t.Errorf("recovered guidance omits %q", text)
		}
	}

	recoveredDetail, err := engine.Detail(recoveredID)
	if err != nil || recoveredDetail.RetryOf != failedID {
		t.Fatalf("recovered lineage = %+v, %v", recoveredDetail, err)
	}
}

func TestRetryableRemediationRejectsUnrelatedFailures(t *testing.T) {
	base := execution.Projection{
		Kind: "remediation", FindingID: "finding", RetryOf: "previous", Status: "failed",
		Error: "maintenance runner request failed: 422 Unprocessable Entity",
	}
	if !retryableRemediation(execution.Detail{Projection: base}) {
		t.Fatal("runner failure on retry should be eligible")
	}

	for _, detail := range []execution.Detail{
		{Projection: execution.Projection{Kind: "remediation", FindingID: "finding", Status: "failed", Error: base.Error}},
		{Projection: execution.Projection{Kind: "remediation", FindingID: "finding", RetryOf: "previous", Status: "failed", Error: "database unavailable"}},
		{Projection: base, Steps: []execution.StepProjection{{Name: "stage-remediation-1"}}},
	} {
		if retryableRemediation(detail) {
			t.Errorf("unexpectedly eligible: %+v", detail)
		}
	}
}
