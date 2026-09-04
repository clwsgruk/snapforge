package maintenance

import (
	"context"
	"encoding/json"
	"io"
	"log/slog"
	"testing"
	"time"

	"github.com/clwsgruk/snapcrafters-monitor/internal/execution"
	"github.com/clwsgruk/snapcrafters-monitor/internal/harness"
	"github.com/clwsgruk/snapcrafters-monitor/internal/state"
)

type runDetailGateway struct {
	response map[string]any
	err      error
}

func (g runDetailGateway) Get(_ context.Context, _ string, target any) error {
	if g.err != nil {
		return g.err
	}
	data, err := json.Marshal(g.response)
	if err != nil {
		return err
	}
	return json.Unmarshal(data, target)
}

func (runDetailGateway) Do(context.Context, string, string, any) error { return nil }

func (runDetailGateway) FailedRunLog(context.Context, string, string, string) (string, string, int, error) {
	return "", "", 0, nil
}

func TestGitHubRunDetailCombinesTriggerWithCurrentRunState(t *testing.T) {
	store, err := state.New(t.TempDir())
	if err != nil {
		t.Fatalf("state.New() failed: %v", err)
	}
	t.Cleanup(func() {
		if err := store.Close(); err != nil {
			t.Errorf("store.Close() failed: %v", err)
		}
	})
	observationRef, err := store.CreateDocument(t.Context(), "observation", "example", map[string]any{
		"failed_runs": []map[string]any{{
			"id": 42, "run_attempt": 2, "head_sha": "abc", "name": "Publish",
			"html_url": "https://github.com/snapcrafters/example/actions/runs/42",
		}},
	})
	if err != nil {
		t.Fatalf("CreateDocument() failed: %v", err)
	}
	finding := harness.Finding{
		ID: "finding-1", Repository: "snapcrafters/example", Kind: "failed-run", Fingerprint: "failed-run:publish:abc",
		Status: harness.FindingOpen, SourceURL: "https://github.com/snapcrafters/example/actions/runs/42", ObservationRef: observationRef,
	}
	if err := store.UpsertFinding(t.Context(), finding); err != nil {
		t.Fatalf("UpsertFinding() failed: %v", err)
	}
	service := &Service{
		store: store,
		gateway: runDetailGateway{response: map[string]any{
			"id": 42, "name": "Publish", "html_url": finding.SourceURL, "run_attempt": 4,
			"status": "completed", "conclusion": "success", "updated_at": "2026-09-04T13:05:00Z",
		}},
		logger: slog.New(slog.NewTextHandler(io.Discard, nil)),
	}
	detail := execution.Detail{
		Projection: execution.Projection{FindingID: finding.ID},
		Steps: []execution.StepProjection{{
			Name: "rerun-failed-jobs", Output: json.RawMessage(
				`{"run_id":42,"run_url":"https://github.com/snapcrafters/example/actions/runs/42",` +
					`"triggering_attempt":2,"requested":true,"current_attempt":2}`),
		}},
	}

	run := service.githubRunDetail(t.Context(), detail)
	if run == nil {
		t.Fatal("githubRunDetail() = nil")
	}
	if run.TriggeringAttempt != 2 || run.CurrentAttempt != 4 || run.RerunCount != 3 {
		t.Fatalf("attempts = trigger %d current %d reruns %d, want 2, 4, 3",
			run.TriggeringAttempt, run.CurrentAttempt, run.RerunCount)
	}
	if run.Requested == nil || !*run.Requested || run.RequestedAttempt != 3 {
		t.Fatalf("request = %v attempt %d, want true and 3", run.Requested, run.RequestedAttempt)
	}
	if run.Status != "completed" || run.Conclusion != "success" || run.RefreshedAt.IsZero() {
		t.Fatalf("live state = status %q conclusion %q refreshed %v", run.Status, run.Conclusion, run.RefreshedAt)
	}
	wantUpdated := time.Date(2026, 9, 4, 13, 5, 0, 0, time.UTC)
	if !run.UpdatedAt.Equal(wantUpdated) {
		t.Fatalf("updated at = %v, want %v", run.UpdatedAt, wantUpdated)
	}
}

func TestAttachRerunResultRecordsAlreadyAdvancedRun(t *testing.T) {
	run := &execution.GitHubRun{}
	attachRerunResult(run, []execution.StepProjection{{
		Name: "rerun-failed-jobs", Output: json.RawMessage(
			`{"run_id":42,"triggering_attempt":1,"requested":false,"current_attempt":2}`),
	}})
	if run.ID != 42 || run.TriggeringAttempt != 1 || run.CurrentAttempt != 2 || run.RerunCount != 1 ||
		run.Requested == nil || *run.Requested || run.RequestedAttempt != 0 {
		t.Fatalf("run = %#v, want already-advanced attempt 2", run)
	}
}
