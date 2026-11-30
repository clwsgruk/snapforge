package collection

import (
	"errors"
	"os"
	"slices"
	"testing"
	"time"

	"github.com/clwsgruk/snapforge/internal/features/triage"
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

func TestReconcileMarksMissingBatchWithoutReturningItsRepositories(t *testing.T) {
	manifest := twoBatchManifest(t)
	returned := collectArchived(t, manifest, "batch-0001", 1)

	reconciliation, err := Reconcile(ReconcileRequest{Manifest: &manifest, Results: []BatchResult{returned}})
	if err != nil {
		t.Fatalf("reconcile missing batch: %v", err)
	}

	if reconciliation.Status != CoverageIncomplete || !slices.Equal(reconciliation.MissingRepositories, []string{"snapcrafters/beta"}) {
		t.Fatalf("unexpected missing coverage: %#v", reconciliation)
	}

	coverage := reconciliation.Coverage
	if len(coverage.Batches[0].ReturnedRepositories) != 1 || len(coverage.Batches[1].ReturnedRepositories) != 0 {
		t.Fatalf("missing batch returned repositories: %#v", coverage)
	}

	if err := coverage.Validate(); err != nil {
		t.Fatalf("validate incomplete coverage: %v", err)
	}
}

func TestSelectBatchResultsUsesNewestAttemptAndRejectsConflicts(t *testing.T) {
	manifest := twoBatchManifest(t)
	first := collectArchived(t, manifest, "batch-0001", 1)
	retry := collectArchived(t, manifest, "batch-0001", 2)

	selected := SelectBatchResults(manifest, []BatchResult{retry, first})
	if len(selected) != 1 || selected[0].RunAttempt != 2 {
		t.Fatalf("selected results = %#v, want original-manifest attempt 2", selected)
	}

	conflicting := retry

	conflicting.CompletedAt = conflicting.CompletedAt.Add(time.Second)
	if selected := SelectBatchResults(manifest, []BatchResult{retry, conflicting}); len(selected) != 0 {
		t.Fatalf("same-attempt conflict was accepted: %#v", selected)
	}

	otherManifest := manifest
	otherManifest.ScanID = "scan-other"

	other, err := New(observationGateway{}, nil).CollectBatch(t.Context(), otherManifest, "batch-0001", 3, Options{}, triage.New(triage.Registry(), nil))
	if err != nil {
		t.Fatalf("collect mismatched manifest: %v", err)
	}

	selected = SelectBatchResults(manifest, []BatchResult{first, other})
	if len(selected) != 1 || selected[0].RunAttempt != 1 {
		t.Fatalf("mismatched manifest replaced the original result: %#v", selected)
	}
}

func TestReconcileCarriesInventoryAndObservationTimes(t *testing.T) {
	manifest, err := NewManifest(DiscoverRequest{
		ScanID: "scan-times", FetchedAt: time.Date(2026, 11, 30, 9, 0, 0, 0, time.UTC),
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

	reconciliation, err := Reconcile(ReconcileRequest{Manifest: &manifest, Results: []BatchResult{result}})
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
	failure := NewDiscoveryFailure("scan-unavailable", DefaultTokenatorRepository, DefaultTokenatorPath, time.Now())

	reconciliation, err := Reconcile(ReconcileRequest{Failure: &failure})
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
		ScanID: "scan-lost", InventorySource: inventorySourceURL(DefaultTokenatorRepository, DefaultTokenatorPath),
	})
	if err != nil {
		t.Fatalf("reconcile lost discovery: %v", err)
	}

	if reconciliation.Status != CoverageWorkerError {
		t.Fatalf("unexpected lost-discovery status: %#v", reconciliation)
	}
}

func TestLoadBatchResultsIgnoresMalformedArtifact(t *testing.T) {
	manifest := twoBatchManifest(t)
	result := collectArchived(t, manifest, "batch-0001", 1)

	data, err := result.Encode()
	if err != nil {
		t.Fatalf("encode batch: %v", err)
	}

	directory := t.TempDir()
	writeTestFile(t, directory+"/valid.json", data)
	writeTestFile(t, directory+"/malformed.json", []byte("not JSON"))

	results, err := LoadBatchResults(directory)
	if err != nil {
		t.Fatalf("load batch results: %v", err)
	}

	if len(results) != 1 || results[0].BatchID != "batch-0001" {
		t.Fatalf("loaded results = %#v", results)
	}
}

func writeTestFile(t *testing.T, path string, data []byte) {
	t.Helper()

	if err := os.WriteFile(path, data, 0o600); err != nil {
		t.Fatalf("write %s: %v", path, err)
	}
}

func TestReconcileSelectionIsIndependentOfCandidateOrder(t *testing.T) {
	manifest := twoBatchManifest(t)
	first := collectArchived(t, manifest, "batch-0001", 1)
	second := collectArchived(t, manifest, "batch-0001", 2)

	forward := SelectBatchResults(manifest, []BatchResult{first, second})

	reverse := SelectBatchResults(manifest, []BatchResult{second, first})
	if len(forward) != 1 || len(reverse) != 1 || forward[0].RunAttempt != reverse[0].RunAttempt {
		t.Fatal("candidate order changed selected attempt")
	}
}

func TestReconcileRejectsManifestScanBindingMismatch(t *testing.T) {
	manifest := twoBatchManifest(t)

	_, err := Reconcile(ReconcileRequest{ScanID: "scan-other", Manifest: &manifest})
	if !errors.Is(err, ErrInvalidManifest) {
		t.Fatalf("binding mismatch error = %v", err)
	}
}
