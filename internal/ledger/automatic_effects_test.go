package ledger

import (
	"testing"

	"github.com/clwsgruk/snapforge/internal/observation"
)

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
