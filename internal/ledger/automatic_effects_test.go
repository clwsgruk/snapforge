package ledger

import (
	"testing"

	"github.com/clwsgruk/snapforge/internal/databranch"
	"github.com/clwsgruk/snapforge/internal/observation"
	"github.com/clwsgruk/snapforge/internal/operation"
)

func TestMonitorKeepsExistingFirstAttemptClaim(t *testing.T) {
	const legacyID = "336cf718af4f251204fc28f8e35b53e5"

	r := reduction{now: testPublishTime}
	action := databranch.PendingAction{
		Repository: "snapcrafters/example", FindingID: "finding-failure", ID: "action-one",
		Kind: string(operation.ActionRerun), State: databranch.ActionSubmitted, RequestID: "req-auto-" + legacyID,
		OperationID: "op-scan-1", BindingHash: "bound",
		Effect: &databranch.EffectBinding{Run: &operation.EffectTargetRun{Repository: "snapcrafters/example", ID: 42, Attempt: 1}},
	}

	claim := r.effectClaim(action, action.OperationID, nil)
	if claim.ID != "op-auto-apply-"+legacyID || claim.RequestID != action.RequestID {
		t.Fatalf("existing claim changed identity: %+v", claim)
	}

	if _, ok := databranch.AutomaticEffectFor(databranch.Dashboard{PendingActions: []databranch.PendingAction{action}}, claim, true); !ok {
		t.Fatal("existing claim cannot reconcile its original target")
	}
}

func TestWorkflowDisableEpisodes(t *testing.T) {
	workflow := observation.Workflow{
		Repository: "snapcrafters/example", ID: 123, State: "disabled_inactivity",
		URL: "https://github.com/snapcrafters/example/blob/main/.github/workflows/check.yml",
	}

	base := observation.Finding{
		ID: "finding-a", Kind: observation.WorkflowInactivity, Fingerprint: workflow.InactivityFingerprint(),
		Repository: workflow.Repository, SourceURL: workflow.URL, Status: observation.FindingOpen,
	}
	if id := inactivityEpisode(base, []observation.Finding{base}); id != base.ID {
		t.Fatalf("ongoing inactivity changed ID to %s", id)
	}

	previous := base
	previous.Status, previous.ResolvedAt = observation.FindingResolved, testPublishTime
	next := base

	next.ID = inactivityEpisode(base, []observation.Finding{previous})
	if next.ID == base.ID || inactivityEpisode(base, []observation.Finding{previous, next}) != next.ID {
		t.Fatal("expected a new stable finding after observed reactivation")
	}
}
