package collection

import (
	"testing"
	"time"

	"hegel.dev/go/hegel"

	"github.com/clwsgruk/snapforge/internal/operation"
)

func TestOperatorBatchRequestSurvivesNormalizationAndReconcile(t *testing.T) {
	hegel.Test(t, func(ht *hegel.T) {
		requestID := hegel.Draw(ht, hegel.FromRegex(`req-[0-9a-f]{32}`, true))
		manifest := twoBatchManifest(t)
		run := reconcileTestRun(1)
		artifacts := make([]operation.Envelope, 0, len(manifest.Batches))

		for _, batch := range manifest.Batches {
			prepared, err := BuildBatchEnvelope(collectArchived(t, manifest, batch.ID, run.Attempt), run, manifest.Inventory.FetchedAt.Add(2*time.Hour))
			if err != nil {
				ht.Fatalf("prepare operator batch: %v", err)
			}

			artifact := prepared.Envelope
			artifact.RequestID = requestID

			raw, err := EncodeEnvelope(artifact)
			if err != nil {
				ht.Fatalf("encode operator batch: %v", err)
			}

			normalized, retained, err := NormalizeBatchEnvelope(manifest, batch.ID, run, requestID, raw, prepared.Detail, operation.StepSuccess, artifact.OccurredAt)
			if err != nil || normalized.RequestID != requestID || !normalized.ScanBatch.Repositories[0].Complete || len(retained) == 0 {
				ht.Fatalf("normalization lost completed operator batch %s: %v", batch.ID, err)
			}

			artifact = normalized
			artifacts = append(artifacts, artifact)
		}

		request := ReconcileRequest{Manifest: &manifest, Run: run, RequestID: requestID, Artifacts: artifacts}

		result, err := Reconcile(request)
		if err != nil || result.Status != CoverageComplete {
			ht.Fatalf("reconcile lost operator batches: %s %v", result.Reason, err)
		}

		request.RequestID += "-different"

		result, err = Reconcile(request)
		if err != nil || len(result.MissingRepositories) != len(manifest.Repositories()) {
			ht.Fatalf("reconcile accepted a different operator request: %#v, %v", result.Coverage, err)
		}
	}, hegel.WithTestCases(20))
}
