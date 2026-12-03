package ledger

import (
	"fmt"
	"strings"
	"testing"
	"time"

	"github.com/clwsgruk/snapforge/internal/databranch"
	"github.com/clwsgruk/snapforge/internal/observation"
	"github.com/clwsgruk/snapforge/internal/operation"
	"hegel.dev/go/hegel"
)

func TestClassificationRequiresCurrentVerifiedScanAndExactResult(t *testing.T) {
	t.Parallel()

	hegel.Test(t, func(ht *hegel.T) {
		repo := "snapcrafters/test"
		observed := testPublishTime.Add(-2 * time.Hour)
		runID := hegel.Draw(ht, hegel.Integers[int64](10, 10000))
		finding, source := classificationFixture(repo, observed, runID+3)
		eventScan, _ := directScanFixture(t, runID, 1, repo, observed)
		result := operation.RepositoryScan{Repository: repo, Complete: true, Findings: []observation.Finding{finding}, Observation: &observation.Observation{SchemaVersion: 3, CollectedAt: observed.Format(time.RFC3339), RepositorySource: "inventory", Repositories: []string{repo}}}
		result.Classifications = []observation.Classification{{
			ID: source.AssessmentID, Repository: repo, FindingID: finding.ID, CreatedAt: observed,
			ClassifierID: "unclassified-job", Disposition: observation.Unknown, Evidence: []string{},
		}}
		result.Observation.FailedRuns = []observation.WorkflowRun{{
			Repository: repo, ID: source.RunID, Attempt: source.RunAttempt,
			HeadSHA: source.HeadSHA, Path: source.WorkflowPath,
		}}
		result.ClassificationSources = []operation.ClassificationSource{source}

		ref, member, err := operation.EncodeScanRepository(result, observed)
		if err != nil {
			ht.Fatal(err)
		}

		eventScan.ScanResult.Repositories = []operation.ScanRepositoryRef{ref}

		payload, err := operation.Encode(eventScan)
		if err != nil {
			ht.Fatal(err)
		}

		archive := encodeTestArchive(ht, map[string][]byte{"envelope.json": payload, ref.Path(): member})
		handoff := databranch.ResultHandoff{OperationID: eventScan.OperationID, Phase: databranch.PhaseScan, RunID: runID, RunAttempt: 1, ArtifactID: 42, PayloadDigest: operation.PayloadDigest(payload)}

		direct, err := readDirectArchive(archive, handoff, ActionsRun{Repository: directRepo, ID: runID, Attempt: 1, Workflow: operation.MonitorWorkflow})
		if err != nil {
			ht.Fatal(err)
		}

		change, _, err := applyDirectResult(testBase(), handoff, direct, true, testOptions())
		if err != nil {
			ht.Fatal(err)
		}

		state := advanceState(ht, testBase(), change)
		id := source.ClassificationID(repo)

		reservation, found := state.Operations[id]
		if !found {
			ht.Fatalf("coverage did not reserve classification %s", id)
		}

		if _, current := databranch.CurrentClassificationSource(state.Dashboard, reservation.Operation); !current {
			ht.Fatal("verified reservation does not bind the current observation")
		}

		variant := hegel.Draw(ht, hegel.Integers(0, 5))
		if variant == 1 {
			state.Dashboard.Findings[0].LastSeenAt = observed.Add(time.Minute)
		}

		if variant == 2 {
			state.Dashboard.Observations.FailedRuns[0].Attempt++
		}

		if variant == 3 {
			state.Dashboard.Classifications[0].Authoritative = true
			state.Dashboard.Classifications[0].Disposition = observation.Blocked
		}

		verdict := &operation.ClassificationResult{Source: source, Disposition: observation.NonTransient, Confidence: 0.9}
		if variant == 4 {
			verdict.Source.EvidenceDigest = "sha256:" + strings.Repeat("b", 64)
		}

		actor := operation.AutomaticRepairActor
		if variant == 5 {
			actor = "manual-user"
		}

		event := operation.Envelope{
			SchemaVersion: operation.SchemaVersion, OperationID: id, Kind: operation.KindClassify,
			EventID: "evt-classify-test", Run: &operation.Run{Repository: "clwsgruk/snapforge", Workflow: operation.MonitorWorkflow, ID: runID, Attempt: 1},
			OccurredAt: observed.Add(time.Hour), Subject: reservation.Operation.Subject, Actor: actor,
			Status: operation.StatusSucceeded, Outcome: operation.OutcomeCompleted, Reason: operation.ClassificationReason(operation.OutcomeCompleted),
			Classification: verdict,
		}
		if variant == 4 || variant == 5 {
			if _, err := reduceEvents(state, event); err == nil {
				ht.Fatalf("accepted unbound classification for variant %d", variant)
			}

			return
		}

		state, _ = applyChange(ht, state, event)
		got := state.Operations[id].Operation

		want := operation.OutcomeStaleBinding
		if variant == 0 {
			want = operation.OutcomeCompleted
		}

		if got.Outcome != want {
			ht.Fatalf("classification outcome = %q, want %q", got.Outcome, want)
		}

		latest := databranch.LatestClassification(state.Dashboard.Classifications, repo, finding.ID)
		if variant == 0 && latest.SourceURL != finding.SourceURL {
			ht.Fatalf("agent assessment source = %q, want %q", latest.SourceURL, finding.SourceURL)
		}

		if (latest.ClassifierID == operation.ClassifierAgentID) != (variant == 0) {
			ht.Fatalf("unexpected disposition projection for variant %d: %+v", variant, latest)
		}
	})
}

func classificationFixture(repo string, observed time.Time, runID int64) (observation.Finding, operation.ClassificationSource) {
	finding := observation.Finding{
		ID: "finding-test", Repository: repo, Kind: "failed-run", Status: observation.FindingOpen,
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
