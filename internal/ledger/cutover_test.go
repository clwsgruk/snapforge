package ledger

import (
	"errors"
	"net/http"
	"strings"
	"testing"
	"time"

	"github.com/clwsgruk/snapforge/internal/databranch"
	"github.com/clwsgruk/snapforge/internal/operation"
)

func TestRerunCannotPlanAcrossDataReset(t *testing.T) {
	t.Parallel()

	fake := newFakeGit()

	publisher := directTestPublisher(t, fake, func(w http.ResponseWriter, r *http.Request) bool {
		var created time.Time

		switch r.URL.Path {
		case "/repos/" + directRepo + "/actions/runs/42":
			created = testPublishTime.Add(-time.Minute)
		case "/repos/" + directRepo + "/actions/runs/42/attempts/2":
			created = testPublishTime.Add(time.Minute)
		default:
			return false
		}

		writeFakeJSON(w, map[string]any{
			"id": 42, "run_attempt": 2, "path": ".github/workflows/monitor.yaml", "event": "schedule",
			"head_branch": "gha", "head_sha": strings.Repeat("a", 40), "head_repository": map[string]string{"full_name": directRepo},
			"actor": map[string]any{"login": "actor", "id": 3}, "triggering_actor": map[string]any{"login": "actor", "id": 3},
			"created_at": created,
		})

		return true
	})
	if _, err := publisher.PlanMonitor(t.Context(), 42, 2); !errors.Is(err, ErrArtifactBinding) || fake.patchSuccess != 0 {
		t.Fatalf("old run advanced fresh data: committed=%d error=%v", fake.patchSuccess, err)
	}
}

func TestHeldPlanPreviewsRepairWithoutClaim(t *testing.T) {
	t.Parallel()

	fake := newFakeGit()
	publisher := directTestPublisher(t, fake, nil)
	run := ActionsRun{CreatedAt: testPublishTime, Repository: directRepo, Workflow: operation.MonitorWorkflow, ID: 42, Attempt: 1}
	event, files := directScanFixture(t, run.ID, run.Attempt, "snapcrafters/example", testPublishTime)
	handoff := databranch.ResultHandoff{
		RunID: run.ID, RunAttempt: run.Attempt, Phase: databranch.PhaseScan, OperationID: event.OperationID,
		ArtifactID: 7, PayloadDigest: operation.PayloadDigest(files["envelope.json"]),
	}

	result, err := readDirectArchive(encodeTestArchive(t, files), handoff, run)
	if err != nil {
		t.Fatal(err)
	}

	head, err := publisher.directHead(t.Context())
	if err != nil {
		t.Fatal(err)
	}

	if _, err := publisher.commitDirectResult(t.Context(), head, handoff, result); err != nil {
		t.Fatal(err)
	}

	publisher.Options.HoldAdmission = true

	plan, err := publisher.PlanMonitor(t.Context(), run.ID, run.Attempt)
	if err != nil {
		t.Fatal(err)
	}

	if plan.Held == nil || len(plan.Held.Include) != 1 || len(plan.Repairs.Include) != 0 || len(plan.Effects.Include) != 0 {
		t.Fatalf("unexpected held plan: %+v", plan)
	}

	state, err := publisher.API.Load(t.Context(), Head{CommitSHA: plan.CommitSHA}, nil)
	if err != nil {
		t.Fatal(err)
	}

	for _, op := range state.Dashboard.Operations {
		if op.ID == plan.Held.Include[0].ID {
			t.Fatalf("preview published a claim for %s", op.ID)
		}
	}

	publisher.Options.HoldAdmission = false

	replayed, err := publisher.PlanMonitor(t.Context(), run.ID, run.Attempt)
	if err != nil || replayed.CommitSHA != plan.CommitSHA || replayed.Held == nil || len(replayed.Repairs.Include) != 0 {
		t.Fatalf("replayed preview: %+v, %v", replayed, err)
	}
}
