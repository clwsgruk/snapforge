package ledger

import (
	"fmt"
	"testing"
	"time"

	"github.com/clwsgruk/snapforge/internal/observation"
	"github.com/clwsgruk/snapforge/internal/operation"
	"hegel.dev/go/hegel"
)

func TestAutomaticRepairRequiresExactPublishedCoverage(t *testing.T) {
	t.Parallel()

	hegel.Test(t, func(ht *hegel.T) {
		runID := hegel.Draw(ht, hegel.Integers[int64](1, 1000000))
		repository := fmt.Sprintf("snapcrafters/repo-%d", runID)
		observed := testPublishTime.Add(-time.Hour)
		authoritative := hegel.Draw(ht, hegel.Booleans())
		sourceDefect := hegel.Draw(ht, hegel.Booleans())
		late := hegel.Draw(ht, hegel.Booleans())
		finding := observation.Finding{
			ID: "finding-source-defect", Repository: repository, Kind: "failed-run", Status: observation.FindingOpen,
			FirstSeenAt: observed, LastSeenAt: observed,
		}

		classification := observation.Classification{
			ID: "classification-test", FindingID: finding.ID, Repository: repository, CreatedAt: observed,
			Authoritative: authoritative, ClassifierID: "test-policy", Disposition: observation.Transient,
		}
		if sourceDefect {
			classification.Disposition = observation.NonTransient
		}

		batch, coverage := testScanEvents(runID, repository, observed, []observation.Finding{finding})
		batch.ScanBatch.Repositories[0].Classifications = []observation.Classification{classification}

		digest, err := batch.ScanBatch.Digest()
		if err != nil {
			ht.Fatalf("digest scan batch: %v", err)
		}

		coverage.Scan.Batches[0].ResultDigest = digest

		id := operation.AutomaticRepairID(repository, finding.ID)
		base := testBase()

		staged, _ := applyChange(ht, base, batch)
		if _, exists := staged.Operations[id]; exists {
			ht.Fatal("unpublished coverage reserved an automatic repair")
		}

		if late {
			_, newer := testScanEvents(runID+1, repository, observed.Add(10*time.Minute), nil)
			staged, _ = applyChange(ht, staged, newer)
		}

		covered, _ := applyChange(ht, staged, coverage)
		record, exists := covered.Operations[id]

		want := authoritative && sourceDefect && !late
		if exists != want {
			ht.Fatalf("reserved=%t, want %t; audit=%+v; quarantined=%+v", exists, want, covered.Dashboard.Audit, covered.Dashboard.Quarantined)
		}

		if !exists {
			return
		}

		reservation := record.Operation
		if reservation.Status != operation.StatusPending || reservation.Kind != operation.KindRepair ||
			reservation.Subject != (operation.Subject{Repository: repository, FindingID: finding.ID}) ||
			reservation.RequestID != "" || reservation.Lineage != (operation.Lineage{}) {
			ht.Fatalf("unexpected automatic reservation: %+v", reservation)
		}

		// A later publisher may not have loaded the operation record. It
		// relies on its snapshot projection to avoid resetting the child.
		delete(covered.Operations, id)

		updatedAt := observed.Add(time.Minute)
		finding.LastSeenAt = updatedAt
		classification.CreatedAt = updatedAt
		classification.ID = "classification-later"
		laterBatch, laterCoverage := testScanEvents(runID+2, repository, updatedAt, []observation.Finding{finding})
		laterBatch.ScanBatch.Repositories[0].Classifications = []observation.Classification{classification}

		laterDigest, err := laterBatch.ScanBatch.Digest()
		if err != nil {
			ht.Fatalf("digest later scan batch: %v", err)
		}

		laterCoverage.Scan.Batches[0].ResultDigest = laterDigest

		repeated, _ := applyChange(ht, covered, laterBatch, laterCoverage)
		if _, exists := repeated.Operations[id]; exists {
			ht.Fatal("a later scan replaced the existing reservation record")
		}
	})
}

func TestAutomaticRepairRunBindsActionsIdentity(t *testing.T) {
	t.Parallel()

	hegel.Test(t, func(ht *hegel.T) {
		repository, finding := "snapcrafters/test", "finding-42"
		id := operation.AutomaticRepairID(repository, finding)
		title := fmt.Sprintf("snapforge:repair:op=%s;repo=%s;finding=%s;parent=-;retry=-;iteration=0;request=-",
			id, repository, finding)
		canonicalActor := hegel.Draw(ht, hegel.Booleans())
		canonicalBinding := hegel.Draw(ht, hegel.Booleans())
		run := ActionsRun{Workflow: "repair.yml", DisplayTitle: title, TriggeringActor: operation.AutomaticRepairActor}

		if canonicalActor {
			run.TriggeringActorID = operation.AutomaticRepairActorID
		}

		if !canonicalBinding {
			run.DisplayTitle = fmt.Sprintf("snapforge:repair:op=%s;repo=%s;finding=%s;parent=-;retry=-;iteration=0;request=-",
				id, repository, "finding-other")
		}

		_, err := expectedForRun(run)
		if (err == nil) != (canonicalActor && canonicalBinding) {
			ht.Fatalf("automatic dispatch validation = %v", err)
		}
	})
}
