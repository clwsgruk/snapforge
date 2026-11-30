package collection

import (
	"slices"
	"testing"

	"hegel.dev/go/hegel"

	"github.com/clwsgruk/snapforge/internal/observation"
	"github.com/clwsgruk/snapforge/internal/operation"
)

func TestOperatorBatchRequestSurvivesNormalizationAndReconcile(t *testing.T) {
	hegel.Test(t, func(ht *hegel.T) {
		requestID := hegel.Draw(ht, hegel.FromRegex(`req-[0-9a-f]{32}`, true))
		manifest := twoBatchManifest(t)
		run := reconcileTestRun(1)
		artifacts := make([]BatchArtifact, 0, len(manifest.Batches))

		for _, batch := range manifest.Batches {
			artifact := archivedArtifact(t, manifest, batch.ID, run.Attempt)
			artifact.Envelope.RequestID = requestID

			raw, err := EncodeEnvelope(artifact.Envelope)
			if err != nil {
				ht.Fatalf("encode operator batch: %v", err)
			}

			detail, err := artifact.Detail.Encode()
			if err != nil {
				ht.Fatalf("encode operator batch detail: %v", err)
			}

			normalized, retained, err := NormalizeBatchEnvelope(manifest, batch.ID, run, requestID, raw, detail, operation.StepSuccess, artifact.Envelope.OccurredAt)
			if err != nil || normalized.RequestID != requestID || !normalized.ScanBatch.Repositories[0].Complete || len(retained) == 0 {
				ht.Fatalf("normalization lost completed operator batch %s: %v", batch.ID, err)
			}

			artifact.Envelope = normalized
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

func TestSelectBatchArtifactsMatchesAttemptOracle(t *testing.T) {
	hegel.Test(t, func(ht *hegel.T) {
		manifest := twoBatchManifest(t)
		reconcileAttempt := hegel.Draw(ht, hegel.Integers(1, 4))
		expected := map[string]int{}
		candidates := []BatchArtifact{}

		for _, batch := range manifest.Batches {
			bestAttempt, conflictAtBest := -1, false

			for range 2 {
				include := hegel.Draw(ht, hegel.Booleans())
				attempt := hegel.Draw(ht, hegel.Integers(1, 5))
				otherRun := hegel.Draw(ht, hegel.Booleans())
				conflict := hegel.Draw(ht, hegel.Booleans())

				if !include {
					continue
				}

				artifact := archivedArtifact(t, manifest, batch.ID, attempt)
				if otherRun {
					run := *artifact.Envelope.Run
					run.Repository = "other/controller"
					artifact.Envelope.Run = &run
				}

				candidates = append(candidates, artifact)
				if conflict {
					candidates = append(candidates, selectionConflictVariant(artifact))
				}

				eligible := !otherRun && attempt <= reconcileAttempt
				if !eligible {
					continue
				}

				switch {
				case attempt > bestAttempt:
					bestAttempt, conflictAtBest = attempt, conflict
				case attempt == bestAttempt:
					conflictAtBest = conflictAtBest || conflict
				}
			}

			if conflictAtBest {
				bestAttempt = -1
			}

			expected[batch.ID] = bestAttempt
		}

		for index := len(candidates) - 1; index > 0; index-- {
			other := hegel.Draw(ht, hegel.Integers(0, index))
			candidates[index], candidates[other] = candidates[other], candidates[index]
		}

		selected := SelectBatchArtifacts(manifest, reconcileTestRun(reconcileAttempt), "", candidates)

		byBatch := make(map[string]BatchArtifact, len(selected))
		for _, artifact := range selected {
			byBatch[artifact.Envelope.ScanBatch.BatchID] = artifact
		}

		for batchID, wantAttempt := range expected {
			artifact, present := byBatch[batchID]
			if wantAttempt < 0 {
				if present {
					ht.Fatalf("%s was selected, want missing coverage", batchID)
				}

				continue
			}

			gotAttempt := -1
			if present {
				gotAttempt = artifact.Envelope.ScanBatch.RunAttempt
			}

			if gotAttempt != wantAttempt {
				ht.Fatalf("%s attempt = %d (present %t), want %d", batchID, gotAttempt, present, wantAttempt)
			}
		}
	})
}

func selectionConflictVariant(artifact BatchArtifact) BatchArtifact {
	variant := artifact
	section := *artifact.Envelope.ScanBatch
	section.Repositories = slices.Clone(artifact.Envelope.ScanBatch.Repositories)
	observed := *section.Repositories[0].Observation
	observed.Workflows = append(slices.Clone(observed.Workflows), observation.Workflow{
		Repository: section.Repositories[0].Repository,
		Name:       "Conflicting observation",
		Path:       ".github/workflows/conflict.yml",
		State:      "active",
	})
	section.Repositories[0].Observation = &observed
	variant.Envelope.ScanBatch = &section
	variant.Detail = nil

	return variant
}
