package ledger

import (
	"slices"
	"testing"

	"github.com/clwsgruk/snapforge/internal/observation"
	"github.com/clwsgruk/snapforge/internal/operation"
	"github.com/clwsgruk/snapforge/internal/snapshot"
)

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
	dashboard.LastScan = &snapshot.Scan{ID: "scan-one", OperationID: "op-scan-one", Status: snapshot.ScanComplete}
	dashboard.Coverage = []snapshot.RepositoryCoverage{{Repository: workflow.Repository, ScanID: dashboard.LastScan.ID, CollectedAt: r.now}}
	dashboard.Observations.DisabledWorkflows = []observation.Workflow{workflow}
	dashboard.Findings = []observation.Finding{finding}
	action := enableAction(dashboard, finding)
	dashboard.PendingActions = []snapshot.PendingAction{action}
	want := snapshot.Control{Action: string(operation.ActionEnable), SubjectID: action.ID, BindingHash: action.BindingHash, Enabled: true}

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
