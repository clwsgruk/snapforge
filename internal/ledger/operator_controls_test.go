package ledger

import (
	"slices"
	"strings"
	"testing"

	"github.com/clwsgruk/snapforge/internal/databranch"
	"github.com/clwsgruk/snapforge/internal/observation"
	"github.com/clwsgruk/snapforge/internal/operation"
)

func TestActiveRunsRetireUnrequestedCancellationSuggestions(t *testing.T) {
	r := reduction{state: testBase(), now: testPublishTime}
	d := &r.state.Dashboard
	run := observation.WorkflowRun{Repository: "snapcrafters/example", ID: 42, Attempt: 2, HeadSHA: strings.Repeat("a", 40)}
	d.LastScan = &databranch.Scan{OperationID: "op-scan-one"}
	d.Observations.InProgressRuns = []observation.WorkflowRun{run}
	old := scanAction(d.LastScan.OperationID, run.Repository, "", operation.ActionCancel, "Cancel workflow run", "", &databranch.EffectBinding{
		Run: &operation.EffectTargetRun{Repository: run.Repository, ID: run.ID, Attempt: run.Attempt}, HeadSHA: run.HeadSHA,
	}, r.now)
	approved := old
	approved.ID += "-approved"
	approved.State = databranch.ActionApproved
	approved.RequestID = "operator-request"
	d.PendingActions = []databranch.PendingAction{old, approved}

	r.projectScanActions()
	r.projectOperatorControls()

	if len(d.PendingActions) != 2 || d.PendingActions[0].State != databranch.ActionInvalidated || d.PendingActions[1].State != databranch.ActionApproved {
		t.Fatalf("unexpected cancellation states: %+v", d.PendingActions)
	}

	if slices.ContainsFunc(d.AllowedControls, func(c databranch.Control) bool { return c.Action == string(operation.ActionCancel) }) {
		t.Fatal("active workflow still offers cancellation")
	}
}

func TestPublishReenableControlForCurrentInactivity(t *testing.T) {
	r := reduction{state: testBase(), now: testPublishTime}
	dashboard := &r.state.Dashboard
	workflow := observation.Workflow{
		Repository: "snapcrafters/example", ID: 123, State: "disabled_inactivity",
		URL: "https://github.com/snapcrafters/example/blob/main/.github/workflows/check.yml",
	}
	finding := observation.Finding{
		ID: "finding-one", Kind: observation.WorkflowInactivity, Repository: workflow.Repository, SourceURL: workflow.URL,
		Fingerprint: workflow.InactivityFingerprint(), Status: observation.FindingOpen, LastSeenAt: r.now,
	}
	dashboard.LastScan = &databranch.Scan{ID: "scan-one", OperationID: "op-scan-one", Status: databranch.ScanComplete}
	dashboard.Coverage = []databranch.RepositoryCoverage{{Repository: workflow.Repository, ScanID: dashboard.LastScan.ID, CollectedAt: r.now}}
	dashboard.Observations.DisabledWorkflows = []observation.Workflow{workflow}
	dashboard.Findings = []observation.Finding{finding}
	action := enableAction(dashboard, finding)
	dashboard.PendingActions = []databranch.PendingAction{action}
	want := databranch.Control{Action: string(operation.ActionEnable), SubjectID: action.ID, BindingHash: action.BindingHash, Enabled: true}

	r.projectOperatorControls()

	if !slices.Contains(dashboard.AllowedControls, want) {
		t.Fatalf("missing re-enable control: %+v", dashboard.AllowedControls)
	}

	dashboard.Coverage[0].Stale = true

	r.projectOperatorControls()

	if slices.Contains(dashboard.AllowedControls, want) {
		t.Fatal("stale observation retained re-enable control")
	}
}

func TestNotifyQueueFollowsCurrentParticipationAndPreservesSettledActions(t *testing.T) {
	r := reduction{state: testBase(), now: testPublishTime}
	d := &r.state.Dashboard
	repo := "snapcrafters/example"
	issue := observation.Issue{Repository: repo, Number: 42, URL: "https://github.com/" + repo + "/issues/42", FYIEligible: true}
	d.LastScan = &databranch.Scan{ID: "scan-one", OperationID: "op-scan-one", Status: databranch.ScanComplete}
	d.Coverage = []databranch.RepositoryCoverage{{Repository: repo, ScanID: d.LastScan.ID, CollectedAt: r.now}}
	d.Observations.TestingIssues = []observation.Issue{issue}
	d.Findings = []observation.Finding{{ID: "finding-issue", Kind: "testing-issue", Repository: repo, SourceURL: issue.URL, Status: observation.FindingOpen, LastSeenAt: r.now}}
	r.projectScanActions()

	if len(d.PendingActions) != 1 {
		t.Fatalf("eligible issue queue = %+v", d.PendingActions)
	}

	action := d.PendingActions[0]
	control := databranch.Control{Action: string(operation.ActionNotify), SubjectID: action.ID, BindingHash: action.BindingHash, Enabled: true}

	for _, step := range []struct {
		eligible, stale bool
		want            databranch.ActionState
	}{
		{eligible: true, want: databranch.ActionPending},
		{want: databranch.ActionInvalidated},
		{eligible: true, stale: true, want: databranch.ActionInvalidated},
		{eligible: true, want: databranch.ActionPending},
	} {
		d.Observations.TestingIssues[0].FYIEligible = step.eligible
		d.Coverage[0].Stale = step.stale

		r.projectScanActions()
		r.projectOperatorControls()

		if len(d.PendingActions) != 1 || d.PendingActions[0].State != step.want || slices.Contains(d.AllowedControls, control) != (step.want == databranch.ActionPending) ||
			databranch.AutomaticEffectCurrent(*d, action) != (step.want == databranch.ActionPending) {
			t.Fatalf("eligibility %+v: actions %+v, controls %+v", step, d.PendingActions, d.AllowedControls)
		}
	}

	d.PendingActions[0].State = databranch.ActionAcknowledged

	r.projectScanActions()
	r.projectOperatorControls()

	if d.PendingActions[0].State != databranch.ActionAcknowledged || slices.Contains(d.AllowedControls, control) {
		t.Fatal("already handled FYI became pending again")
	}
}

func TestRestorePreviouslyRequestedFYIOnlyAfterConfirmedSkip(t *testing.T) {
	r := reduction{state: testBase()}
	action := databranch.PendingAction{ID: "notice", Kind: string(operation.ActionNotify), State: databranch.ActionInvalidated, RequestID: "request"}

	for _, test := range []struct {
		request string
		outcome operation.Outcome
		want    bool
	}{
		{"request", operation.OutcomeSkippedNoWriteCredential, true},
		{"request", operation.OutcomeStaleBinding, true},
		{"request", operation.OutcomeExpired, true},
		{"request", operation.OutcomeCompleted, false},
		{"request", operation.OutcomeUnknown, false},
		{"unrelated", operation.OutcomeSkippedNoWriteCredential, false},
	} {
		r.state.Dashboard.Operations = []databranch.Operation{{
			Kind: operation.KindApply, Subject: operation.Subject{ActionID: action.ID},
			RequestID: test.request, Outcome: test.outcome,
		}}
		if got := r.canRestoreScanAction(action); got != test.want {
			t.Errorf("restore after %s on %s = %t, want %t", test.outcome, test.request, got, test.want)
		}
	}
}
