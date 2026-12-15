package ledger

import (
	"bytes"
	"errors"
	"fmt"
	"slices"
	"strings"
	"testing"
	"time"

	"github.com/clwsgruk/snapforge/internal/databranch"
	"github.com/clwsgruk/snapforge/internal/observation"
	"github.com/clwsgruk/snapforge/internal/operation"
)

func classificationReservation(t *testing.T) (State, operation.Envelope) {
	t.Helper()

	repo := "snapcrafters/test"
	observed := testPublishTime.Add(-2 * time.Hour)
	runID := int64(42)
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
		t.Fatal(err)
	}

	eventScan.ScanResult.Repositories = []operation.ScanRepositoryRef{ref}

	payload, err := operation.Encode(eventScan)
	if err != nil {
		t.Fatal(err)
	}

	archive := encodeTestArchive(t, map[string][]byte{"envelope.json": payload, ref.Path(): member})
	handoff := databranch.ResultHandoff{OperationID: eventScan.OperationID, Phase: databranch.PhaseScan, RunID: runID, RunAttempt: 1, ArtifactID: 42, PayloadDigest: operation.PayloadDigest(payload)}

	direct, err := readDirectArchive(archive, handoff, ActionsRun{Repository: directRepo, ID: runID, Attempt: 1, Workflow: operation.MonitorWorkflow})
	if err != nil {
		t.Fatal(err)
	}

	change, receipt, err := applyDirectResult(testBase(), handoff, direct, true, testOptions())
	if err != nil {
		t.Fatal(err)
	}

	state := advanceState(t, testBase(), change)
	id := source.ClassificationID(repo)

	reservation, found := state.Operations[id]
	if !found {
		t.Fatalf("coverage did not reserve classification %s", id)
	}

	if _, current := databranch.CurrentClassificationSource(state.Dashboard, reservation.Operation); !current {
		t.Fatal("verified reservation does not bind the current observation")
	}

	want := databranch.WorkItem{ID: id, Repository: repo, Route: string(operation.KindClassify)}
	if !receipt.Accepted || !slices.Equal(receipt.Classifications.Include, []databranch.WorkItem{want}) {
		t.Fatalf("wrong scan receipt: %+v", receipt)
	}

	event := operation.Envelope{
		SchemaVersion: operation.SchemaVersion, OperationID: id, Kind: operation.KindClassify,
		EventID: "evt-classify-test", Run: &operation.Run{Repository: "clwsgruk/snapforge", Workflow: operation.MonitorWorkflow, ID: runID, Attempt: 1},
		OccurredAt: observed.Add(time.Hour), Subject: reservation.Operation.Subject, Actor: operation.AutomaticRepairActor,
		Status: operation.StatusSucceeded, Outcome: operation.OutcomeCompleted, Reason: operation.ClassificationReason(operation.OutcomeCompleted),
		Classification: &operation.ClassificationResult{Source: source, Disposition: observation.NonTransient, Confidence: 0.9},
	}

	return state, event
}

func TestClassificationRequiresCurrentVerifiedScanAndExactResult(t *testing.T) {
	t.Parallel()

	base, event := classificationReservation(t)
	change := checkClassificationEvidencePublication(t, base, event)
	subject := event.Subject

	latest := databranch.LatestClassification(change.Dashboard.Classifications, subject.Repository, subject.FindingID)
	if latest.ClassifierID != operation.ClassifierAgentID || latest.SourceURL != base.Dashboard.Findings[0].SourceURL ||
		!slices.Contains(latest.Evidence, databranch.OperationPath(event.OperationID)) {
		t.Fatalf("agent assessment lost its source or session owner: %+v", latest)
	}

	for _, tc := range []struct {
		name      string
		supersede func(*databranch.Dashboard)
	}{
		{"new observation", func(d *databranch.Dashboard) { d.Findings[0].LastSeenAt = d.Findings[0].LastSeenAt.Add(time.Minute) }},
		{"new attempt", func(d *databranch.Dashboard) { d.Observations.FailedRuns[0].Attempt++ }},
		{"authoritative assessment", func(d *databranch.Dashboard) {
			d.Classifications[0].Authoritative = true
			d.Classifications[0].Disposition = observation.Blocked
		}},
	} {
		t.Run(tc.name, func(t *testing.T) {
			stale, err := cloneState(base)
			if err != nil {
				t.Fatal(err)
			}

			tc.supersede(&stale.Dashboard)
			result, _ := applyChange(t, stale, event)
			op := result.Operations[event.OperationID].Operation

			latest := databranch.LatestClassification(result.Dashboard.Classifications, subject.Repository, subject.FindingID)
			if op.Outcome != operation.OutcomeStaleBinding || op.ClassificationResult != nil || latest.ClassifierID == operation.ClassifierAgentID {
				t.Fatalf("stale classification = %+v, assessment = %+v", op, latest)
			}
		})
	}

	for _, tc := range []struct {
		name   string
		change func(*operation.Envelope)
	}{
		{"foreign digest", func(e *operation.Envelope) {
			e.Classification.Source.EvidenceDigest = "sha256:" + strings.Repeat("b", 64)
			e.OperationID = e.Classification.Source.ClassificationID(e.Subject.Repository)
		}},
		{"foreign actor", func(e *operation.Envelope) { e.Actor = "manual-user" }},
	} {
		t.Run(tc.name, func(t *testing.T) {
			modified, verdict := event, *event.Classification
			modified.Classification = &verdict
			tc.change(&modified)

			if _, err := reduceEvents(base, modified); !errors.Is(err, ErrBindingConflict) {
				t.Fatalf("unbound classification error = %v", err)
			}
		})
	}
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

func checkClassificationEvidencePublication(t *testing.T, base State, event operation.Envelope) Change {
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

	t.Run("projected claim without history", func(t *testing.T) {
		missing := base
		missing.Operations = nil

		change, receipt, err := applyDirectResult(missing, h, result, false, testOptions())
		if !errors.Is(err, ErrBindingConflict) || !change.Empty() || receipt.Accepted {
			t.Fatalf("recreated missing claim history from dashboard: accepted=%t records=%d err=%v", receipt.Accepted, len(change.Records), err)
		}
	})

	path := databranch.EvidencePath(event.OperationID, event.EventID, ref.MemberPath())
	if !slices.ContainsFunc(change.Records, func(rec Record) bool { return rec.Path == path && bytes.Equal(rec.Content, prompt) }) {
		t.Fatalf("missing bound prompt at %s", path)
	}

	record, err := databranch.DecodeOperationRecord(recordAt(change.Records, databranch.OperationPath(event.OperationID)).Content)
	if err != nil {
		t.Fatal(err)
	}

	projected := record.Operation.PublicEvidence
	if record.Operation.Outcome != operation.OutcomeCompleted || len(projected) != 2 || projected[1].Ref != sessionRef || projected[0].Ref != ref || projected[0].Member != ref.MemberPath() || projected[0].EventID != event.EventID {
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

	return change
}
