package ledger

import (
	"bytes"
	"fmt"
	"slices"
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

		if variant == 0 {
			checkClassificationEvidencePublication(ht, state, event)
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
		if variant == 0 && (latest.SourceURL != finding.SourceURL || !slices.Contains(latest.Evidence, databranch.OperationPath(id))) {
			ht.Fatalf("agent assessment lost its source or session owner: %+v", latest)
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

func checkClassificationEvidencePublication(t testing.TB, base State, event operation.Envelope) {
	t.Helper()

	task := operation.AgentTask{Purpose: "classify", Context: []string{"Failed job 42: package"}}

	body, err := task.PublicJSON()
	if err != nil {
		t.Fatal(err)
	}

	prompt := append([]byte("User message"+operation.PromptTaskSeparator), body...)
	ref := operation.PublicEvidenceRef{Name: "job-42-prompt.txt", Kind: operation.PublicEvidencePrompt, Size: len(prompt), Digest: operation.PayloadDigest(prompt)}
	session := []byte(`{"model":"triage","cost_usd":0.125,"status":"completed","result":"transient","transcript":"Tool: read completed"}`)
	sessionRef := operation.PublicEvidenceRef{Name: "job-42-session.json", Kind: operation.PublicEvidenceSession, Size: len(session), Digest: operation.PayloadDigest(session)}
	event.PublicEvidence = []operation.PublicEvidenceRef{ref, sessionRef}

	payload, err := operation.Encode(event)
	if err != nil {
		t.Fatal(err)
	}

	run := event.Run
	h := databranch.ResultHandoff{OperationID: event.OperationID, Phase: databranch.PhaseClassify, RunID: run.ID, RunAttempt: run.Attempt, ArtifactID: 43, PayloadDigest: operation.PayloadDigest(payload)}
	origin := ActionsRun{CreatedAt: testPublishTime, Repository: run.Repository, Workflow: run.Workflow, ID: run.ID, Attempt: run.Attempt}
	files := map[string][]byte{"envelope.json": payload, ref.MemberPath(): prompt, sessionRef.MemberPath(): session}

	result, err := readDirectArchive(encodeTestArchive(t, files), h, origin)
	if err != nil {
		t.Fatal(err)
	}

	change, receipt, err := applyDirectResult(base, h, result, false, testOptions())
	if err != nil || !receipt.Accepted {
		t.Fatalf("publish classification evidence: %+v, %v", receipt, err)
	}

	path := databranch.EvidencePath(event.OperationID, event.EventID, ref.MemberPath())
	if !slices.ContainsFunc(change.Records, func(rec Record) bool { return rec.Path == path && bytes.Equal(rec.Content, prompt) }) {
		t.Fatalf("missing bound prompt at %s", path)
	}

	record, err := databranch.DecodeOperationRecord(recordAt(change.Records, databranch.OperationPath(event.OperationID)).Content)
	if err != nil {
		t.Fatal(err)
	}

	projected := record.Operation.PublicEvidence
	if len(projected) != 2 || projected[1].Ref != sessionRef || projected[0].Ref != ref || projected[0].Member != ref.MemberPath() || projected[0].EventID != event.EventID {
		t.Fatalf("wrong classification refs: %+v", projected)
	}

	if !slices.ContainsFunc(change.Dashboard.Operations, func(op databranch.Operation) bool {
		return op.ID == event.OperationID && slices.Equal(op.PublicEvidence, projected)
	}) {
		t.Fatal("checkpoint omitted the classification evidence")
	}

	files[ref.MemberPath()] = bytes.Repeat([]byte{'x'}, len(prompt))
	if _, err := readDirectArchive(encodeTestArchive(t, files), h, origin); err == nil {
		t.Fatal("accepted substituted classification prompt")
	}
}
