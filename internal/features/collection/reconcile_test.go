package collection

import (
	"errors"
	"os"
	"path/filepath"
	"slices"
	"testing"
	"time"

	"github.com/clwsgruk/snapforge/internal/features/triage"
	"github.com/clwsgruk/snapforge/internal/observation"
	"github.com/clwsgruk/snapforge/internal/operation"
)

func twoBatchManifest(t *testing.T) Manifest {
	t.Helper()

	manifest, err := NewManifest(DiscoverRequest{
		ScanID: "scan-100", BatchSize: 1, FetchedAt: time.Date(2026, 11, 30, 10, 0, 0, 0, time.UTC),
	}, DefaultTokenatorRepository, DefaultTokenatorPath,
		[]byte("org: snapcrafters\nrepos:\n  - name: alpha\n  - name: beta\n"))
	if err != nil {
		t.Fatalf("build two-batch manifest: %v", err)
	}

	return manifest
}

func reconcileTestRun(attempt int) operation.Run {
	return operation.Run{Repository: "clwsgruk/snapforge", Workflow: "monitor.yml", ID: 100, Attempt: attempt, JobID: 500}
}

func collectArchived(t *testing.T, manifest Manifest, batchID string, attempt int) BatchResult {
	t.Helper()

	service := New(observationGateway{}, nil)
	service.now = func() time.Time { return time.Date(2026, 11, 30, 11, 0, 0, 0, time.UTC) }

	result, err := service.CollectBatch(t.Context(), manifest, batchID, attempt, Options{}, triage.New(triage.Registry(), nil))
	if err != nil {
		t.Fatalf("collect %s attempt %d: %v", batchID, attempt, err)
	}

	return result
}

func archivedArtifact(t *testing.T, manifest Manifest, batchID string, attempt int) BatchArtifact {
	t.Helper()

	result := collectArchived(t, manifest, batchID, attempt)
	run := reconcileTestRun(attempt)

	prepared, err := BuildBatchEnvelope(result, run, time.Date(2026, 11, 30, 12, 0, 0, 0, time.UTC))
	if err != nil {
		t.Fatalf("build archived artifact: %v", err)
	}

	return BatchArtifact{Envelope: prepared.Envelope, Detail: &prepared.Result}
}

func TestReconcileMarksMissingBatchWithoutReturningItsRepositories(t *testing.T) {
	manifest := twoBatchManifest(t)
	returned := archivedArtifact(t, manifest, "batch-0001", 1)

	reconciliation, err := Reconcile(ReconcileRequest{Manifest: &manifest, Artifacts: []BatchArtifact{returned}, Run: reconcileTestRun(1)})
	if err != nil {
		t.Fatalf("reconcile missing batch: %v", err)
	}

	if reconciliation.Status != CoverageIncomplete || !slices.Equal(reconciliation.MissingRepositories, []string{"snapcrafters/beta"}) {
		t.Fatalf("unexpected missing coverage: %#v", reconciliation)
	}

	coverage := reconciliation.Coverage
	if len(coverage.Batches[0].ReturnedRepositories) != 1 || len(coverage.Batches[0].CompleteRepositories) != 1 ||
		len(coverage.Batches[1].ReturnedRepositories) != 0 || coverage.Batches[0].RunAttempt != 1 || coverage.Batches[0].ResultDigest == "" {
		t.Fatalf("unexpected batch coverage: %#v", coverage)
	}

	if err := coverage.Validate(); err != nil {
		t.Fatalf("validate incomplete coverage: %v", err)
	}
}

func TestSelectBatchArtifactsUsesNewestAttemptAndRejectsConflicts(t *testing.T) {
	manifest := twoBatchManifest(t)
	first := archivedArtifact(t, manifest, "batch-0001", 1)
	retry := archivedArtifact(t, manifest, "batch-0001", 2)

	selected := SelectBatchArtifacts(manifest, reconcileTestRun(2), "", []BatchArtifact{retry, first})
	if len(selected) != 1 || selected[0].Envelope.ScanBatch.RunAttempt != 2 {
		t.Fatalf("selected artifacts = %#v, want original-manifest attempt 2", selected)
	}

	conflicting := retry
	section := *retry.Envelope.ScanBatch
	section.Repositories = slices.Clone(retry.Envelope.ScanBatch.Repositories)
	observed := *section.Repositories[0].Observation
	observed.Workflows = append(slices.Clone(observed.Workflows), observation.Workflow{
		Repository: "snapcrafters/alpha", Name: "Additional", Path: ".github/workflows/additional.yml", State: "active",
	})
	section.Repositories[0].Observation = &observed
	conflicting.Envelope.ScanBatch = &section
	conflicting.Detail = nil

	if selected := SelectBatchArtifacts(manifest, reconcileTestRun(2), "", []BatchArtifact{retry, conflicting}); len(selected) != 0 {
		t.Fatalf("same-attempt conflict was accepted: %#v", selected)
	}

	otherManifest := manifest
	otherManifest.ScanID = "scan-other"
	otherResult := collectArchived(t, otherManifest, "batch-0001", 3)

	otherPrepared, err := BuildBatchEnvelope(otherResult, reconcileTestRun(3), time.Now())
	if err == nil || otherPrepared.Envelope.ScanBatch != nil {
		t.Fatal("mismatched monitor scan ID produced an envelope")
	}

	selected = SelectBatchArtifacts(manifest, reconcileTestRun(2), "", []BatchArtifact{first, retry})
	if len(selected) != 1 || selected[0].Envelope.ScanBatch.RunAttempt != 2 {
		t.Fatalf("candidate order changed the selected attempt: %#v", selected)
	}
}

func TestSelectBatchArtifactsRejectsAnotherMonitorRun(t *testing.T) {
	manifest := twoBatchManifest(t)
	artifact := archivedArtifact(t, manifest, "batch-0001", 1)
	otherRun := reconcileTestRun(1)
	otherRun.ID = 999
	artifact.Envelope.Run = &otherRun

	selected := SelectBatchArtifacts(manifest, reconcileTestRun(1), "", []BatchArtifact{artifact})
	if len(selected) != 0 {
		t.Fatal("artifact from another monitor run was accepted")
	}
}

func TestReconcileCarriesInventoryAndObservationTimes(t *testing.T) {
	manifest, err := NewManifest(DiscoverRequest{
		ScanID: "scan-100", FetchedAt: time.Date(2026, 11, 30, 9, 0, 0, 0, time.UTC),
	}, DefaultTokenatorRepository, DefaultTokenatorPath, []byte("org: snapcrafters\nrepos:\n  - name: example\n"))
	if err != nil {
		t.Fatalf("build timestamp manifest: %v", err)
	}

	collectedAt := time.Date(2026, 11, 30, 10, 0, 0, 0, time.UTC)
	service := New(assessedBatchGateway{}, nil)
	service.now = func() time.Time { return collectedAt }

	result, err := service.CollectBatch(t.Context(), manifest, "batch-0001", 1, Options{}, triage.New(triage.Registry(), nil))
	if err != nil {
		t.Fatalf("collect timestamp batch: %v", err)
	}

	run := reconcileTestRun(1)

	prepared, err := BuildBatchEnvelope(result, run, collectedAt.Add(time.Hour))
	if err != nil {
		t.Fatalf("build timestamp envelope: %v", err)
	}

	artifact := BatchArtifact{Envelope: prepared.Envelope, Detail: &prepared.Result}

	reconciliation, err := Reconcile(ReconcileRequest{Manifest: &manifest, Artifacts: []BatchArtifact{artifact}, Run: run})
	if err != nil {
		t.Fatalf("reconcile timestamp batch: %v", err)
	}

	if reconciliation.Status != CoverageComplete || !reconciliation.Coverage.Inventory.FetchedAt.Equal(manifest.Inventory.FetchedAt) {
		t.Fatalf("inventory timestamp changed: %#v", reconciliation.Coverage)
	}

	if len(reconciliation.Routes.Routes) != 1 || reconciliation.Routes.Routes[0].Action != "rerun" ||
		!reconciliation.Routes.Routes[0].ObservedAt.Equal(collectedAt) {
		t.Fatalf("unexpected due-work route: %#v", reconciliation.Routes)
	}
}

func TestReconcileFailedInventory(t *testing.T) {
	failure := NewDiscoveryFailure("scan-100", DefaultTokenatorRepository, DefaultTokenatorPath, time.Now())

	reconciliation, err := Reconcile(ReconcileRequest{Failure: &failure, Run: reconcileTestRun(1)})
	if err != nil {
		t.Fatalf("reconcile failed inventory: %v", err)
	}

	if reconciliation.Status != CoverageInventoryUnavailable || reconciliation.Coverage.Inventory.Digest != "" ||
		len(reconciliation.Coverage.ExpectedRepositories) != 0 {
		t.Fatalf("unexpected inventory failure: %#v", reconciliation)
	}
}

func TestReconcileWithoutAnyDiscoveryResultIsWorkerError(t *testing.T) {
	reconciliation, err := Reconcile(ReconcileRequest{
		ScanID: "scan-100", InventorySource: inventorySourceURL(DefaultTokenatorRepository, DefaultTokenatorPath), Run: reconcileTestRun(1),
	})
	if err != nil {
		t.Fatalf("reconcile lost discovery: %v", err)
	}

	if reconciliation.Status != CoverageWorkerError {
		t.Fatalf("unexpected lost-discovery status: %#v", reconciliation)
	}
}

func TestLoadBatchArtifactsIgnoresMalformedEnvelope(t *testing.T) {
	manifest := twoBatchManifest(t)
	artifact := archivedArtifact(t, manifest, "batch-0001", 1)

	envelopeData, err := EncodeEnvelope(artifact.Envelope)
	if err != nil {
		t.Fatalf("encode envelope: %v", err)
	}

	detailData, err := artifact.Detail.Encode()
	if err != nil {
		t.Fatalf("encode detail: %v", err)
	}

	directory := t.TempDir()
	writeTestFile(t, directory+"/envelope.json", envelopeData)
	writeTestFile(t, directory+"/batch-detail.json", detailData)
	writeTestFile(t, directory+"/other/envelope.json", []byte("not JSON"))

	artifacts, err := LoadBatchArtifacts(directory)
	if err != nil {
		t.Fatalf("load batch artifacts: %v", err)
	}

	if len(artifacts) != 1 || artifacts[0].Envelope.ScanBatch.BatchID != "batch-0001" || artifacts[0].Detail == nil {
		t.Fatalf("loaded artifacts = %#v", artifacts)
	}
}

func writeTestFile(t *testing.T, path string, data []byte) {
	t.Helper()

	if err := os.MkdirAll(filepath.Dir(path), 0o755); err != nil {
		t.Fatalf("create artifact directory: %v", err)
	}

	if err := os.WriteFile(path, data, 0o600); err != nil {
		t.Fatalf("write %s: %v", path, err)
	}
}

func TestReconcileRejectsManifestScanBindingMismatch(t *testing.T) {
	manifest := twoBatchManifest(t)

	_, err := Reconcile(ReconcileRequest{ScanID: "scan-other", Manifest: &manifest, Run: reconcileTestRun(1)})
	if !errors.Is(err, ErrInvalidManifest) {
		t.Fatalf("binding mismatch error = %v", err)
	}
}
