package ledger

import (
	"bytes"
	"errors"
	"fmt"
	"net/http"
	"slices"
	"strings"
	"sync/atomic"
	"testing"
	"time"

	"github.com/clwsgruk/snapforge/internal/databranch"
	"github.com/clwsgruk/snapforge/internal/observation"
	"github.com/clwsgruk/snapforge/internal/operation"
)

// One transient failed run and one overdue FYI exercise both routes in the
// incident. Both must remain available to the planner throughout the handoff.
func monitorDecisionScan(t *testing.T, id int64, repo string, collected time.Time) (operation.Envelope, map[string][]byte) {
	t.Helper()
	event, files := directScanFixture(t, id, 1, repo, collected)
	ref := event.ScanResult.Repositories[0]

	result, err := operation.DecodeScanRepository(files[ref.Path()], ref)
	if err != nil {
		t.Fatal(err)
	}

	target := &result.Observation.FailedRuns[0]
	target.Status, target.Conclusion = "completed", "failure"
	target.Attempt, target.HeadSHA = 1, strings.Repeat("a", 40)
	result.Findings[0].SourceURL = target.AttemptURL()
	result.Classifications[0].SourceURL = target.AttemptURL()
	result.Classifications[0].Disposition = observation.Transient
	issue := observation.Issue{Repository: repo, Number: 67, URL: "https://github.com/" + repo + "/issues/67", FYIEligible: true, CreatedAt: collected.Add(-48 * time.Hour).Format(time.RFC3339)}
	result.Observation.TestingIssues = []observation.Issue{issue}
	result.Findings = append(result.Findings, observation.Finding{
		ID: "finding-issue", Repository: repo, Kind: "testing-issue",
		Status: observation.FindingOpen, FirstSeenAt: collected, LastSeenAt: collected, SourceURL: issue.URL, ObservationRef: "scan:fixture",
	})

	ref, data, err := operation.EncodeScanRepository(result, collected)
	if err != nil {
		t.Fatal(err)
	}

	event.ScanResult.Repositories[0] = ref
	files[ref.Path()] = data

	return event, files
}

func readDecisionState(t *testing.T, p *Publisher, sha string) State {
	t.Helper()

	state, err := p.API.Load(t.Context(), Head{CommitSHA: sha}, nil)
	if err != nil {
		t.Fatal(err)
	}

	return state
}

func reviewControls(d databranch.Dashboard) []databranch.Control {
	return slices.DeleteFunc(slices.Clone(d.AllowedControls), func(c databranch.Control) bool { return c.SubjectID == "" })
}

func TestMonitorReleasesOnlyTheSkippedDecision(t *testing.T) {
	p := directTestPublisher(t, newFakeGit(), nil)
	event, files := monitorDecisionScan(t, 42, "snapcrafters/example", testPublishTime.Add(-time.Minute))

	scan, err := publishScanFixture(t, &p, event, files)
	if err != nil {
		t.Fatal(err)
	}

	scanned := readDecisionState(t, &p, scan.CommitSHA)
	if len(scanned.Dashboard.PendingActions) != 2 || len(reviewControls(scanned.Dashboard)) != 0 || len(scanned.ActiveMonitors[42].Subjects) != 2 {
		t.Fatalf("scan exposed decisions or lost candidates: %+v; %v", scanned.Dashboard.AllowedControls, scanned.ActiveMonitors)
	}

	plan, err := p.PlanMonitor(t.Context(), 42, 1)
	if err != nil || len(plan.Effects.Include) != 2 {
		t.Fatalf("plan = %+v, %v", plan, err)
	}

	state := readDecisionState(t, &p, plan.CommitSHA)
	for _, work := range plan.Effects.Include {
		state = settleDecisionFixture(t, &p, state, work.ID, event.Run)
		if len(reviewControls(state.Dashboard)) != 0 {
			t.Fatal("offered a manual action before the final handoff")
		}
	}

	sha, err := p.FinishMonitor(t.Context(), 42, 1)
	if err != nil {
		t.Fatal(err)
	}

	state = readDecisionState(t, &p, sha)

	controls := reviewControls(state.Dashboard)
	if len(state.ActiveMonitors) != 0 || len(controls) != 1 || controls[0].Action != string(operation.ActionNotify) {
		t.Fatalf("remaining decisions: %v, holds %v", controls, state.ActiveMonitors)
	}

	if replay, err := p.FinishMonitor(t.Context(), 42, 1); err != nil || replay != sha {
		t.Fatalf("completion replay = %s, %v", replay, err)
	}
}

// The rerun succeeds and the FYI is skipped, leaving one manual decision.
func settleDecisionFixture(t *testing.T, p *Publisher, state State, id string, run *operation.Run) State {
	t.Helper()

	index := slices.IndexFunc(state.Dashboard.Operations, func(op databranch.Operation) bool { return op.ID == id })
	if index < 0 {
		t.Fatalf("plan has no claim for %s", id)
	}

	claim := state.Dashboard.Operations[index]

	action, ok := databranch.AutomaticEffectFor(state.Dashboard, claim, false)
	if !ok || action.State != databranch.ActionSubmitted || len(reviewControls(state.Dashboard)) != 0 {
		t.Fatalf("lost automatic claim or offered manual dispatch: %+v", action)
	}

	effect := operation.Envelope{
		SchemaVersion: operation.SchemaVersion, EventID: "evt-" + id, OperationID: id,
		Kind: operation.KindApply, Subject: claim.Subject, Lineage: claim.Lineage, OccurredAt: testPublishTime,
		Run: run, RequestID: claim.RequestID, Intent: claim.Intent, Actor: operation.AutomaticRepairActor,
		Outcome: operation.OutcomeSkippedNoWriteCredential,
	}
	if action.Kind == string(operation.ActionRerun) {
		target := action.Effect.Run
		effect.Outcome = operation.OutcomeCompleted
		effect.Receipt = &operation.EffectReceipt{
			Effect: operation.EffectRerun, Repository: action.Repository, TargetRun: target, RecordedAt: testPublishTime,
			URL: fmt.Sprintf("https://github.com/%s/actions/runs/%d/attempts/%d", action.Repository, target.ID, target.Attempt),
		}
	}

	effect.Status = effect.Outcome.Status()
	effect.OperatorRetryAllowed = effect.Outcome.Retryable()
	handoff := databranch.ResultHandoff{
		OperationID: id, RunID: run.ID, RunAttempt: run.Attempt, Phase: databranch.PhaseEffect,
		ArtifactID: 99, PayloadDigest: operation.PayloadDigest([]byte(effect.EventID)),
	}

	receipt, err := p.commitDirectResult(t.Context(), state.Head, handoff, directResult{event: effect, createdAt: testPublishTime})
	if err != nil {
		t.Fatal(err)
	}

	return readDecisionState(t, p, receipt.CommitSHA)
}

func TestRecoveryFinishesCancelledMonitorWithoutClaims(t *testing.T) {
	var active atomic.Bool
	active.Store(true)

	fake := newFakeGit()
	p := directTestPublisher(t, fake, func(w http.ResponseWriter, r *http.Request) bool {
		if r.URL.Path != "/repos/"+directRepo+"/actions/runs/42" {
			return false
		}

		status := "completed"
		if active.Load() {
			status = "in_progress"
		}

		writeFakeJSON(w, map[string]any{"id": 42, "run_attempt": 2, "status": status, "conclusion": "cancelled", "path": ".github/workflows/monitor.yaml", "head_branch": "main", "head_repository": map[string]string{"full_name": directRepo}})

		return true
	})
	event, files := monitorDecisionScan(t, 42, "snapcrafters/example", testPublishTime.Add(-time.Minute))

	before, err := publishScanFixture(t, &p, event, files)
	if err != nil {
		t.Fatal(err)
	}

	maintenance := operation.Run{Repository: directRepo, Workflow: operation.MaintenanceWorkflow, ID: 99, Attempt: 1}

	recoverRun := func() State {
		t.Helper()

		if err := p.recoverMonitorCompletions(t.Context(), maintenance, testPublishTime); err != nil {
			t.Fatal(err)
		}

		head, err := p.directHead(t.Context())
		if err != nil {
			t.Fatal(err)
		}

		return readDecisionState(t, &p, head.CommitSHA)
	}
	if st := recoverRun(); st.Head.CommitSHA != before.CommitSHA {
		t.Fatal("released reviews during a later active attempt")
	}

	active.Store(false)

	after := recoverRun()
	if len(reviewControls(after.Dashboard)) != 2 || len(after.ActiveMonitors) != 0 {
		t.Fatalf("cancelled run still held: %+v", after.ActiveMonitors)
	}

	path := databranch.MonitorCompletionPath(42, 2)

	record, err := p.API.fileAtPath(t.Context(), path, after.Head.CommitSHA)
	if err != nil {
		t.Fatal(err)
	}

	if _, err := publishScanFixture(t, &p, event, files); err != nil {
		t.Fatal(err)
	}

	replay := recoverRun()

	current, err := p.API.fileAtPath(t.Context(), path, replay.Head.CommitSHA)
	if err != nil || !bytes.Equal(record, current) || len(replay.ActiveMonitors) != 0 {
		t.Fatal("late scan reopened a settled attempt or changed its completion")
	}
}

func TestOverlappingMonitorsRetainOnlyOutstandingHolds(t *testing.T) {
	r := reduction{state: testBase(), now: testPublishTime}
	first := operation.Run{Repository: directRepo, Workflow: operation.MonitorWorkflow, ID: 42, Attempt: 1}
	second := first

	second.ID = 43
	for _, run := range []operation.Run{first, second} {
		r.startMonitor(run)
		r.deferReview(run, "shared")
		r.deferReview(run, fmt.Sprintf("private-%d", run.ID))
	}
	// A failed-jobs rerun can carry earlier claims without re-running scan.
	retry := first
	retry.Attempt++
	r.startMonitor(retry)

	state := r.state
	for _, step := range []struct {
		run  operation.Run
		held []string
	}{
		{first, []string{"private-42", "private-43", "shared"}},
		{second, []string{"private-42", "shared"}},
		{retry, nil},
	} {
		change, err := finishMonitorReviews(state, step.run, []operation.Run{step.run}, testOptions())
		if err != nil {
			t.Fatal(err)
		}

		state = advanceState(t, state, change)

		gate := reduction{state: state}
		for _, subject := range []string{"private-42", "private-43", "shared", "older-approval"} {
			if gate.reviewDeferred(subject) != slices.Contains(step.held, subject) {
				t.Errorf("after %v: wrong hold for %s", step.run, subject)
			}
		}
	}
}

func TestMonitorKeepsEarlierControlsAndDefersNewlyEligibleRetry(t *testing.T) {
	run := operation.Run{Repository: directRepo, Workflow: operation.MonitorWorkflow, ID: 42, Attempt: 1}
	r := reduction{state: testBase(), producer: run}
	r.startMonitor(run)

	previous := databranch.Control{Action: "retry", SubjectID: "old-repair", Enabled: true}
	r.state.Dashboard.AllowedControls = []databranch.Control{previous}
	requalified := databranch.Control{Action: "retry", SubjectID: "requalified-repair", Enabled: true}

	visible := r.availableReviewControls([]databranch.Control{previous, requalified})
	if !slices.Equal(visible, []databranch.Control{previous}) || !r.reviewDeferred(requalified.SubjectID) {
		t.Fatalf("visible controls %v, deferred subjects %v", visible, r.state.ActiveMonitors)
	}
}

func TestOversizedMonitorIndexCannotAdvanceData(t *testing.T) {
	fake := newFakeGit()
	p := directTestPublisher(t, fake, nil)
	base := testBase()
	run := operation.Run{Repository: directRepo, Workflow: operation.MonitorWorkflow, ID: 42, Attempt: 1}

	other := databranch.MonitorReviews{Attempt: 1}
	for i := range databranch.MaxRecordBytes / 128 {
		other.Subjects = append(other.Subjects, fmt.Sprintf("op-%0125d", i))
	}

	base.ActiveMonitors = map[int64]databranch.MonitorReviews{42: {Attempt: 1}, 43: other}

	sha, err := p.publishMonitorCompletions(t.Context(), base, run, []operation.Run{run}, nil)
	if !errors.Is(err, databranch.ErrInvalidRecord) || sha != "" || len(fake.trees) != 1 || fake.patchSuccess != 0 {
		t.Fatalf("oversized monitor index: sha=%q error=%v trees=%d ref updates=%d", sha, err, len(fake.trees), fake.patchSuccess)
	}
}
