package ledger

import (
	"fmt"
	"strings"
	"testing"
	"time"

	"github.com/clwsgruk/snapforge/internal/databranch"
	"github.com/clwsgruk/snapforge/internal/observation"
	"github.com/clwsgruk/snapforge/internal/operation"
)

func TestMonitorReassessesEveryFailedAttempt(t *testing.T) {
	r := reduction{state: testBase(), changes: map[string]Record{}, now: testPublishTime}
	d := &r.state.Dashboard
	repo := "snapcrafters/example"
	finding := observation.Finding{ID: "finding-failure", Kind: "failed-run", Repository: repo, Status: observation.FindingOpen, FirstSeenAt: r.now}
	run := observation.WorkflowRun{Repository: repo, ID: 42, Status: "completed", Conclusion: "failure", HeadSHA: strings.Repeat("a", 40)}

	// All scans see the same finding (workflow and commit), even when a new
	// run starts at attempt 1 or the latest evidence changes disposition.
	for i, step := range []struct {
		runID       int64
		attempt     int
		disposition observation.Disposition
		reruns      int
		repairs     int
		owned       int
	}{
		{42, 1, observation.Transient, 1, 0, 0},
		{42, 1, observation.Transient, 0, 0, 1},
		{42, 2, observation.Transient, 1, 0, 0},
		{42, 2, observation.Transient, 0, 0, 1},
		{43, 1, observation.Transient, 1, 0, 0},
		{43, 2, observation.Blocked, 0, 0, 0},
		{43, 3, observation.NonTransient, 0, 1, 0},
	} {
		r.now = r.now.Add(time.Minute)
		run.ID, run.Attempt = step.runID, step.attempt
		scanID := fmt.Sprintf("scan-%d", i+1)
		d.LastScan = &databranch.Scan{
			ID: scanID, OperationID: "op-" + scanID, Status: databranch.ScanComplete,
			Run: operation.Run{Repository: directRepo, Workflow: operation.MonitorWorkflow, ID: int64(i + 1), Attempt: 1},
		}
		d.Coverage = []databranch.RepositoryCoverage{{Repository: repo, ScanID: scanID, CollectedAt: r.now}}
		finding.SourceURL, finding.LastSeenAt, finding.ObservationRef = run.AttemptURL(), r.now, scanID
		d.Findings, d.Observations.FailedRuns = []observation.Finding{finding}, []observation.WorkflowRun{run}
		d.Classifications = append(d.Classifications, observation.Classification{
			ID:        "classification-" + scanID,
			FindingID: finding.ID, Repository: repo, SourceURL: run.AttemptURL(), CreatedAt: r.now, Authoritative: true, Disposition: step.disposition,
		})
		r.projectScanActions()

		plan := databranch.MonitorPlan{Owner: *directOwner(d.LastScan.Run)}
		if err := r.reserveMonitorWork(&plan, d.LastScan); err != nil {
			t.Fatal(err)
		}

		if len(plan.Effects.Include) != step.reruns || len(plan.Repairs.Include) != step.repairs || plan.AlreadyOwned != step.owned {
			t.Fatalf("scan %d, target %d/%d (%s): plan %+v", i+1, run.ID, run.Attempt, step.disposition, plan)
		}

		for _, item := range plan.Effects.Include {
			claim := r.state.Operations[item.ID].Operation

			action, ok := databranch.AutomaticEffectFor(*d, claim, false)
			if !ok || action.Effect.Run.ID != run.ID || action.Effect.Run.Attempt != run.Attempt {
				t.Fatalf("scan %d reserved the wrong target: %+v", i+1, action)
			}
		}
	}
}

func TestMonitorPlanLeavesYoungNoticesAvailableForLaterScans(t *testing.T) {
	t.Parallel()

	repository := "snapcrafters/example"
	now := testPublishTime
	young := now.Add(-operation.FYICooldown + time.Second).Format(time.RFC3339)
	due := now.Add(-operation.FYICooldown).Format(time.RFC3339)

	dashboard := EmptyDashboard("test", now)
	dashboard.Observations.TestingIssues = []observation.Issue{{Repository: repository, Number: 42, CreatedAt: young}}
	dashboard.Observations.PullRequests = []observation.PullRequest{{Repository: repository, Number: 43, CreatedAt: due}}
	action := databranch.PendingAction{
		Repository: repository, Kind: string(operation.ActionNotify),
		Effect: &databranch.EffectBinding{IssueKind: "issue", IssueNumber: 42},
	}

	if noticeDue(dashboard, action, now) || !noticeDue(dashboard, action, now.Add(time.Second)) {
		t.Fatal("issue eligibility did not wait for the creation-time cooldown")
	}

	action.Effect.IssueKind, action.Effect.IssueNumber = "pull-request", 43
	if !noticeDue(dashboard, action, now) {
		t.Fatal("pull request should become eligible when the cooldown ends")
	}
}

func TestMonitorReconsidersRefusedTimeoutOnce(t *testing.T) {
	r := reduction{state: testBase(), changes: map[string]Record{}, now: testPublishTime}
	d := &r.state.Dashboard
	run := observation.WorkflowRun{
		Repository: "snapcrafters/ruff", ID: 44591154904, Attempt: 44, HeadSHA: strings.Repeat("a", 40),
		Status: "completed", Conclusion: "cancelled",
	}
	finding := observation.Finding{
		ID: "finding-ruff", Repository: run.Repository, Status: observation.FindingOpen, Kind: "failed-run",
		SourceURL: run.AttemptURL(), FirstSeenAt: r.now, LastSeenAt: r.now,
	}
	d.Findings, d.Observations.FailedRuns = []observation.Finding{finding}, []observation.WorkflowRun{run}
	d.LastScan = &databranch.Scan{
		ID: "scan-2", OperationID: "op-scan-2", Status: databranch.ScanComplete,
		Run: operation.Run{Repository: directRepo, Workflow: operation.MonitorWorkflow, ID: 2, Attempt: 1},
	}
	d.Coverage = []databranch.RepositoryCoverage{{Repository: run.Repository, ScanID: d.LastScan.ID, CollectedAt: r.now}}
	d.Classifications = []observation.Classification{{
		ID: "classification-2", FindingID: finding.ID, Repository: run.Repository,
		SourceURL: run.AttemptURL(), CreatedAt: r.now, Authoritative: true, Disposition: observation.Transient, GitHubJobTimeout: true,
	}}

	legacy := scanAction("op-scan-1", run.Repository, finding.ID, operation.ActionRerun, "", "", &databranch.EffectBinding{
		Run: &operation.EffectTargetRun{Repository: run.Repository, ID: run.ID, Attempt: run.Attempt}, HeadSHA: run.HeadSHA,
	}, r.now)
	refused := r.effectClaim(legacy, legacy.OperationID, nil)
	refused.Status, refused.Outcome = operation.StatusSkipped, operation.OutcomePolicyRefused
	legacy.State, legacy.RequestID = databranch.ActionAcknowledged, refused.RequestID
	d.PendingActions = []databranch.PendingAction{legacy}

	if err := r.storeClaim(refused); err != nil {
		t.Fatal(err)
	}

	for _, want := range []int{1, 0} {
		r.projectScanActions()

		plan := databranch.MonitorPlan{Owner: *directOwner(d.LastScan.Run)}
		if err := r.reserveMonitorWork(&plan, d.LastScan); err != nil {
			t.Fatal(err)
		}

		if len(plan.Effects.Include) != want || r.state.Operations[refused.ID].Operation.Outcome != operation.OutcomePolicyRefused {
			t.Fatalf("expected %d fresh reruns and the original refusal, got plan %+v", want, plan)
		}

		for _, item := range plan.Effects.Include {
			action, ok := databranch.AutomaticEffectFor(*d, r.state.Operations[item.ID].Operation, false)
			if !ok || action.Effect.TimeoutConclusion != run.Conclusion || *action.Effect.Run != *legacy.Effect.Run {
				t.Fatalf("new claim lost the timeout or its exact target: %+v", action)
			}
		}
	}
}
