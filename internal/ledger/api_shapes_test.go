package ledger

import (
	"encoding/json"
	"testing"
	"time"

	"hegel.dev/go/hegel"
)

func TestActionsAPIObjectShapes(t *testing.T) {
	t.Parallel()

	hegel.Test(t, func(ht *hegel.T) {
		runID := hegel.Draw(ht, hegel.Integers[int64](1, 1<<53))
		actorID := hegel.Draw(ht, hegel.Integers[int64](1, 1<<31))
		login := hegel.Draw(ht, hegel.SampledFrom([]string{"jnsgruk", "github-actions[bot]", "snapforge-operator[bot]"}))

		runJSON, err := json.Marshal(map[string]any{
			"id": runID, "run_attempt": 2, "path": ".github/workflows/monitor.yml", "event": "workflow_dispatch",
			"head_branch": "gha", "head_sha": "0123456789abcdef0123456789abcdef01234567",
			"head_repository":  map[string]any{"full_name": "clwsgruk/snapforge"},
			"triggering_actor": map[string]any{"login": login, "id": actorID},
			"display_title":    "snapshot", "updated_at": "2026-11-30T12:00:00Z",
			"head_commit": map[string]any{"id": "ignored-live-field"}, "run_started_at": "2026-11-30T11:59:00Z",
		})
		if err != nil {
			ht.Fatalf("marshal run fixture: %v", err)
		}

		var run actionsRunResponse
		if err := json.Unmarshal(runJSON, &run); err != nil {
			ht.Fatalf("decode live-shaped run: %v", err)
		}

		if run.ID != runID || run.TriggeringActor.Login != login || run.TriggeringActor.ID != actorID {
			ht.Fatalf("run/actor shape changed: %+v", run)
		}

		artifactJSON, err := json.Marshal(map[string]any{
			"id": 101, "name": "snapforge-envelope-evt-1", "expired": false,
			"created_at": "2026-11-30T12:00:00Z", "workflow_run": map[string]any{"id": runID},
			"digest": "sha256:ignored", "size_in_bytes": 1234,
		})
		if err != nil {
			ht.Fatalf("marshal artifact fixture: %v", err)
		}

		var artifact actionsArtifact
		if err := json.Unmarshal(artifactJSON, &artifact); err != nil {
			ht.Fatalf("decode live-shaped artifact: %v", err)
		}

		if artifact.WorkflowRun.ID != runID || artifact.CreatedAt != time.Date(2026, 11, 30, 12, 0, 0, 0, time.UTC) {
			ht.Fatalf("artifact shape changed: %+v", artifact)
		}

		var comparison struct {
			Status string `json:"status"`
		}
		if err := json.Unmarshal([]byte(`{"status":"behind","total_commits":3}`), &comparison); err != nil || comparison.Status != "behind" {
			ht.Fatalf("decode compare response: %+v, %v", comparison, err)
		}

		var invalid actionsRunResponse
		if err := json.Unmarshal([]byte(`{"triggering_actor":"github-actions[bot]"}`), &invalid); err == nil {
			ht.Fatal("string-shaped triggering_actor was accepted")
		}
	})
}
