package collection

import (
	"bytes"
	"testing"
	"time"

	"github.com/clwsgruk/snapforge/internal/operation"
)

func TestCoverageEnvelopeReferencesExactDigestAndMarksMissing(t *testing.T) {
	manifest := twoBatchManifest(t)
	artifact := archivedArtifact(t, manifest, "batch-0001", 1)
	run := reconcileTestRun(1)

	reconciliation, err := Reconcile(ReconcileRequest{Manifest: &manifest, Artifacts: []BatchArtifact{artifact}, Run: run})
	if err != nil {
		t.Fatalf("reconcile accepted artifact: %v", err)
	}

	envelope, err := BuildCoverageEnvelope(reconciliation, run, time.Date(2026, 11, 30, 13, 0, 0, 0, time.UTC))
	if err != nil {
		t.Fatalf("build coverage envelope: %v", err)
	}

	if envelope.Outcome != operation.OutcomeScanIncomplete || len(envelope.Scan.Batches) != 2 {
		t.Fatalf("missing batch placeholder is absent from coverage: %#v", envelope.Scan)
	}

	wantDigest, err := artifact.Envelope.ScanBatch.Digest()
	if err != nil {
		t.Fatalf("digest accepted section: %v", err)
	}

	batch := envelope.Scan.Batches[0]
	if batch.ResultDigest != wantDigest || batch.RunAttempt != 1 {
		t.Fatalf("coverage digest = %q, want %q", batch.ResultDigest, wantDigest)
	}

	missing := envelope.Scan.Batches[1]
	if missing.RunAttempt != 0 || missing.ResultDigest != "" || len(missing.ReturnedRepositories) != 0 || len(missing.CompleteRepositories) != 0 {
		t.Fatalf("missing batch can authorize a result: %#v", missing)
	}

	encoded, err := EncodeEnvelope(envelope)
	if err != nil {
		t.Fatalf("encode coverage envelope: %v", err)
	}

	if _, err := operation.Decode(encoded); err != nil {
		t.Fatalf("decode coverage envelope: %v", err)
	}

	if bytes.Contains(encoded, []byte(`"run_attempt": 0`)) || bytes.Contains(encoded, []byte(`"result_digest": ""`)) {
		t.Fatalf("missing batch serialized empty digest bindings instead of omitting them: %s", encoded)
	}
}

func TestCoverageEnvelopeCompletesAndUsesFreshAttemptEvent(t *testing.T) {
	manifest := twoBatchManifest(t)
	artifacts := []BatchArtifact{
		archivedArtifact(t, manifest, "batch-0001", 1),
		archivedArtifact(t, manifest, "batch-0002", 1),
	}
	firstRun := reconcileTestRun(1)

	reconciliation, err := Reconcile(ReconcileRequest{Manifest: &manifest, Artifacts: artifacts, Run: firstRun})
	if err != nil {
		t.Fatalf("reconcile complete artifacts: %v", err)
	}

	first, err := BuildCoverageEnvelope(reconciliation, firstRun, time.Now())
	if err != nil {
		t.Fatalf("build first coverage: %v", err)
	}

	secondRun := reconcileTestRun(2)

	retryReconciliation, err := Reconcile(ReconcileRequest{Manifest: &manifest, Artifacts: artifacts, Run: secondRun})
	if err != nil {
		t.Fatalf("reconcile earlier batches on retry: %v", err)
	}

	second, err := BuildCoverageEnvelope(retryReconciliation, secondRun, time.Now())
	if err != nil {
		t.Fatalf("build retry coverage: %v", err)
	}

	if first.Outcome != operation.OutcomeCompleted || second.Outcome != operation.OutcomeCompleted ||
		first.EventID == second.EventID || first.OperationID != second.OperationID {
		t.Fatal("coverage completion or fresh event identity is wrong")
	}
}

func TestReconcileRejectsBatchAttemptFromFuture(t *testing.T) {
	manifest := twoBatchManifest(t)
	future := archivedArtifact(t, manifest, "batch-0001", 3)

	selected := SelectBatchArtifacts(manifest, reconcileTestRun(2), "", []BatchArtifact{future})
	if len(selected) != 0 {
		t.Fatal("batch attempt later than reconcile was accepted")
	}
}

func TestBatchEventsShareOperationButHaveBatchSpecificEventIDs(t *testing.T) {
	manifest := twoBatchManifest(t)
	first := archivedArtifact(t, manifest, "batch-0001", 1)
	second := archivedArtifact(t, manifest, "batch-0002", 1)

	if first.Envelope.OperationID != "op-"+manifest.ScanID || second.Envelope.OperationID != "op-"+manifest.ScanID ||
		first.Envelope.EventID == second.Envelope.EventID || first.Envelope.Status != operation.StatusRunning ||
		second.Envelope.Outcome != "" {
		t.Fatal("batch events do not share non-terminal scan identity correctly")
	}
}

func TestCoverageEnvelopeForUnavailableInventory(t *testing.T) {
	failure := NewDiscoveryFailure("scan-100", DefaultTokenatorRepository, DefaultTokenatorPath, time.Now())
	run := reconcileTestRun(1)

	reconciliation, err := Reconcile(ReconcileRequest{Failure: &failure, Run: run})
	if err != nil {
		t.Fatalf("reconcile unavailable inventory: %v", err)
	}

	envelope, err := BuildCoverageEnvelope(reconciliation, run, time.Now())
	if err != nil {
		t.Fatalf("build unavailable inventory envelope: %v", err)
	}

	if envelope.Outcome != operation.OutcomeInventoryUnavailable || envelope.Scan == nil {
		t.Fatalf("unexpected unavailable inventory envelope: %#v", envelope)
	}
}
