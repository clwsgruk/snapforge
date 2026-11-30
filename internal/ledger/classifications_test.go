package ledger

import (
	"fmt"
	"strings"
	"testing"
	"time"

	"github.com/clwsgruk/snapforge/internal/harness"
	"github.com/clwsgruk/snapforge/internal/observation"
	"github.com/clwsgruk/snapforge/internal/operation"
	"github.com/clwsgruk/snapforge/internal/snapshot"
	"hegel.dev/go/hegel"
)

func TestClassificationRequiresCurrentVerifiedScanAndExactResult(t *testing.T) {
	t.Parallel()

	hegel.Test(t, func(ht *hegel.T) {
		repo := "snapcrafters/test"
		observed := testPublishTime.Add(-2 * time.Hour)
		runID := hegel.Draw(ht, hegel.Integers[int64](10, 10000))
		finding, source := classificationFixture(repo, observed, runID+3)
		batch, coverage := testScanEvents(runID, repo, observed, []harness.Finding{finding})
		result := &batch.ScanBatch.Repositories[0]
		result.Classifications = []harness.Classification{{
			ID: source.AssessmentID, Repository: repo, FindingID: finding.ID, CreatedAt: observed,
			ClassifierID: "unclassified-job", Disposition: harness.Unknown, Evidence: []string{},
		}}
		result.Observation.FailedRuns = []observation.WorkflowRun{{
			Repository: repo, ID: source.RunID, Attempt: source.RunAttempt,
			HeadSHA: source.HeadSHA, Path: source.WorkflowPath,
		}}
		result.ClassificationSources = []operation.ClassificationSource{source}

		digest, err := batch.ScanBatch.Digest()
		if err != nil {
			ht.Fatal(err)
		}

		coverage.Scan.Batches[0].ResultDigest = digest
		id := source.ClassificationID(repo)

		staged, _ := applyChange(ht, testBase(), batch)
		if _, found := staged.Operations[id]; found {
			ht.Fatal("batch without coverage reserved classification")
		}

		state, _ := applyChange(ht, staged, coverage)

		reservation, found := state.Operations[id]
		if !found {
			ht.Fatalf("coverage did not reserve classification: %+v", state.Dashboard.Quarantined)
		}

		if _, current := snapshot.CurrentClassificationSource(state.Dashboard, reservation.Operation); !current {
			ht.Fatal("verified reservation does not bind the current observation")
		}

		variant := hegel.Draw(ht, hegel.Integers(0, 6))
		if variant == 1 {
			state.Dashboard.Findings[0].LastSeenAt = observed.Add(time.Minute)
		}

		if variant == 2 {
			state.Dashboard.Observations.FailedRuns[0].Attempt++
		}

		if variant == 3 {
			state.Dashboard.Classifications[0].Authoritative = true
			state.Dashboard.Classifications[0].Disposition = harness.Blocked
		}

		verdict := &operation.ClassificationResult{Source: source, Disposition: harness.NonTransient, Confidence: 0.9}
		if variant == 4 {
			verdict.Source.EvidenceDigest = "sha256:" + strings.Repeat("b", 64)
		}

		actor := operation.AutomaticRepairActor
		if variant == 5 {
			actor = "manual-user"
		}

		event := operation.Envelope{
			SchemaVersion: operation.SchemaVersion, OperationID: id, Kind: operation.KindClassify,
			EventID: "evt-classify-test", Run: &operation.Run{Repository: "clwsgruk/snapforge", Workflow: operation.ClassificationWorkflow, ID: runID + 1, Attempt: 1},
			OccurredAt: observed.Add(time.Hour), Subject: reservation.Operation.Subject, Actor: actor,
			Status: operation.StatusSucceeded, Outcome: operation.OutcomeCompleted, Reason: operation.ClassificationReason(operation.OutcomeCompleted),
			Classification: verdict,
		}
		if variant == 6 {
			recorder := operation.Run{Repository: event.Run.Repository, Workflow: "sweep.yml", ID: runID + 8, Attempt: 1}

			recovered, err := operation.RecoveredRecord(operation.Expected{
				OperationID: id, Kind: operation.KindClassify, Run: *event.Run, Subject: event.Subject,
				OccurredAt: observed.Add(10 * time.Minute), RecordedBy: &recorder,
			}, operation.OutcomeUnknown, "")
			if err != nil {
				ht.Fatal(err)
			}

			state, _ = applyChange(ht, state, recovered)

			_, latest := testScanEvents(runID+4, repo, observed.Add(20*time.Minute), nil)
			latest.Outcome, latest.Status = operation.OutcomeScanIncomplete, operation.StatusFailed
			entry := &latest.Scan.Batches[0]
			entry.RunAttempt, entry.ResultDigest = 0, ""
			entry.CompleteRepositories, entry.ReturnedRepositories = []string{}, []string{}

			state, _ = applyChange(ht, state, latest)
			if state.Dashboard.Findings[0].Status != harness.FindingOpen {
				ht.Fatal("incomplete coverage must retain the open finding")
			}
		}

		state, _ = applyChange(ht, state, event)
		got := state.Operations[id].Operation

		want := operation.OutcomeStaleBinding
		if variant == 0 {
			want = operation.OutcomeCompleted
		}

		if variant == 4 || variant == 5 {
			want = ""
		}

		if got.Outcome != want {
			ht.Fatalf("classification outcome = %q, want %q: %+v", got.Outcome, want, state.Dashboard.Quarantined)
		}

		_, repaired := state.Operations[operation.AutomaticRepairID(repo, finding.ID)]
		if repaired != (variant == 0) {
			ht.Fatalf("classification proposed a repair for variant %d: %t", variant, repaired)
		}

		latest := snapshot.LatestClassification(state.Dashboard.Classifications, repo, finding.ID)
		if (latest.ClassifierID == operation.ClassifierAgentID) != (variant == 0) {
			ht.Fatalf("unexpected disposition projection for variant %d: %+v", variant, latest)
		}
	})
}

func classificationFixture(repo string, observed time.Time, runID int64) (harness.Finding, operation.ClassificationSource) {
	finding := harness.Finding{
		ID: "finding-test", Repository: repo, Kind: "failed-run", Status: harness.FindingOpen,
		FirstSeenAt: observed, LastSeenAt: observed, ObservationRef: fmt.Sprintf("scan:%d", runID),
		SourceURL: fmt.Sprintf("https://github.com/%s/actions/runs/%d/attempts/1", repo, runID),
	}
	source := operation.ClassificationSource{
		FindingID: finding.ID, ObservationRef: finding.ObservationRef, ObservedAt: observed,
		PolicyRevision: operation.ClassificationPolicyRevision, RunID: runID, RunAttempt: 1,
		HeadSHA: strings.Repeat("a", 40), WorkflowPath: ".github/workflows/build.yml",
		EvidenceDigest: "sha256:" + strings.Repeat("a", 64),
	}
	source.AssessmentID = operation.AssessmentID(finding.ID, finding.ObservationRef, source.PolicyRevision, "unclassified-job")

	return finding, source
}
