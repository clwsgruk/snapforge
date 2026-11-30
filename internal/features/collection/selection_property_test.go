package collection

import (
	"slices"
	"testing"

	"hegel.dev/go/hegel"

	"github.com/clwsgruk/snapforge/internal/observation"
)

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

		selected := SelectBatchArtifacts(manifest, reconcileTestRun(reconcileAttempt), candidates)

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
