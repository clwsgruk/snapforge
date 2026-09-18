package dashboard

import (
	"context"
	"testing"

	"github.com/clwsgruk/snapforge/internal/execution"
	"github.com/clwsgruk/snapforge/internal/harness"
	"github.com/clwsgruk/snapforge/internal/snapshot"
	"github.com/clwsgruk/snapforge/internal/state"
)

type repository struct {
	snapshot snapshot.Snapshot
	err      error
}

func TestCurrentIncludesDurableAuditAndConfiguration(t *testing.T) {
	store := newTestStore(t)

	_, err := store.SaveDocument(t.Context(), "repository_inventory", "current", map[string]any{"repositories": []string{"snapcrafters/example"}})
	if err != nil {
		t.Fatalf("SaveDocument() failed: %v", err)
	}

	saveConfigurationErr := store.SaveConfiguration(t.Context(), map[string]any{"write-actions": false})
	if saveConfigurationErr != nil {
		t.Fatalf("SaveConfiguration() failed: %v", saveConfigurationErr)
	}

	_, appendAuditErr := store.AppendAudit(t.Context(), map[string]any{"repo": "snapcrafters/example", "action": "rerun", "mode": "dry-run", "status": "planned"})
	if appendAuditErr != nil {
		t.Fatalf("AppendAudit() failed: %v", appendAuditErr)
	}

	view, err := New(store).Current(t.Context())
	if err != nil {
		t.Fatalf("Current() failed: %v", err)
	}

	if len(view.AuditLog) != 1 {
		t.Fatalf("audit count = %d, want 1", len(view.AuditLog))
	}

	if view.AuditLog[0].Action != "rerun" {
		t.Errorf("audit action = %q, want rerun", view.AuditLog[0].Action)
	}

	if string(view.Configuration["write-actions"]) != "false" {
		t.Errorf("write-actions = %s, want false", view.Configuration["write-actions"])
	}
}

func TestCurrentIncludesConfigurationBeforeFirstSnapshot(t *testing.T) {
	store := newTestStore(t)

	saveConfigurationErr := store.SaveConfiguration(t.Context(), map[string]any{"runner-root": "/var/lib/runner"})
	if saveConfigurationErr != nil {
		t.Fatalf("SaveConfiguration() failed: %v", saveConfigurationErr)
	}

	view, err := New(store).Current(t.Context())
	if err != nil {
		t.Fatalf("Current() failed: %v", err)
	}

	if view.Summary.Health != "starting" {
		t.Errorf("health = %q, want starting", view.Summary.Health)
	}

	if string(view.Configuration["runner-root"]) != `"/var/lib/runner"` {
		t.Errorf("runner-root = %s, want /var/lib/runner", view.Configuration["runner-root"])
	}
}

func (r repository) LatestSnapshot(context.Context) (snapshot.Snapshot, error) {
	return r.snapshot, r.err
}

type harnessRepository struct {
	repository
	findings []harness.Finding
	actions  []harness.ActionItem
}

func (r harnessRepository) Findings(context.Context, harness.FindingStatus, int) ([]harness.Finding, error) {
	return r.findings, nil
}

func (harnessRepository) Classifications(context.Context, string, int) ([]harness.Classification, error) {
	return nil, nil
}

func (r harnessRepository) ActionItems(context.Context, harness.ActionState, int) ([]harness.ActionItem, error) {
	return r.actions, nil
}

type executionFixture struct{ items []execution.Projection }

func (f executionFixture) Executions(int) ([]execution.Projection, error) { return f.items, nil }

func newTestStore(t *testing.T) *state.Store {
	t.Helper()

	store, err := state.New(t.TempDir())
	if err != nil {
		t.Fatalf("open store: %v", err)
	}

	t.Cleanup(func() {
		if err := store.Close(); err != nil {
			t.Errorf("close store: %v", err)
		}
	})

	return store
}

func TestCurrentSummaryPolicy(t *testing.T) {
	for _, tc := range []struct {
		name        string
		snapshot    snapshot.Snapshot
		snapshotErr error
		findings    []harness.Finding
		actions     []harness.ActionItem
		executions  []execution.Projection
		want        Summary
	}{
		{
			name: "healthy", snapshot: snapshot.EmptySnapshot(), want: Summary{Health: "healthy"},
		},
		{
			name:     "observed failure",
			snapshot: snapshot.Snapshot{Repositories: []string{"example/repo"}, FailedRuns: []snapshot.WorkflowRun{{Repository: "example/repo"}}},
			want:     Summary{RepositoryCount: 1, FailedCount: 1, Health: "attention"},
		},
		{
			name:     "configuration error",
			snapshot: snapshot.Snapshot{ConfigErrors: []snapshot.ConfigError{{Message: "broken"}}},
			want:     Summary{NeedsReviewCount: 1, Health: "degraded"},
		},
		{
			name:     "configuration takes precedence over failure",
			snapshot: snapshot.Snapshot{FailedRuns: []snapshot.WorkflowRun{{ID: 42}}, ConfigErrors: []snapshot.ConfigError{{Message: "broken"}}},
			actions:  []harness.ActionItem{{State: harness.ActionPending}},
			want:     Summary{FailedCount: 1, NeedsReviewCount: 2, Health: "degraded"},
		},
		{
			name: "starting retains durable work counts", snapshotErr: ErrNoSnapshot,
			findings: []harness.Finding{
				{Repository: "example/one", Kind: "failed-run", Status: harness.FindingOpen},
				{Repository: "example/two", Kind: "testing-issue", Status: harness.FindingResolved},
			},
			actions:    []harness.ActionItem{{State: harness.ActionPending}, {State: harness.ActionApproved}},
			executions: []execution.Projection{{Status: "queued"}},
			want:       Summary{RepositoryCount: 2, FailedCount: 1, InProgressCount: 1, NeedsReviewCount: 1, Health: "starting"},
		},
		{
			name:     "finding only open failure",
			findings: []harness.Finding{{Repository: "example/repo", Kind: "failed-run", Status: harness.FindingOpen}},
			want:     Summary{RepositoryCount: 1, FailedCount: 1, Health: "attention"},
		},
		{
			name: "resolved failures and other finding kinds are healthy",
			findings: []harness.Finding{
				{Repository: "example/repo", Kind: "failed-run", Status: harness.FindingResolved},
				{Repository: "example/repo", Kind: "testing-issue", Status: harness.FindingOpen},
			},
			want: Summary{RepositoryCount: 1, Health: "healthy"},
		},
		{
			name:     "observed counts exceed durable counts",
			snapshot: snapshot.Snapshot{Repositories: []string{"example/one", "example/two"}, FailedRuns: []snapshot.WorkflowRun{{ID: 1}, {ID: 2}}},
			findings: []harness.Finding{{Repository: "example/one", Kind: "failed-run", Status: harness.FindingOpen}},
			want:     Summary{RepositoryCount: 2, FailedCount: 2, Health: "attention"},
		},
		{
			name:     "durable counts exceed observed counts without summing",
			snapshot: snapshot.Snapshot{Repositories: []string{"example/one"}, FailedRuns: []snapshot.WorkflowRun{{ID: 1}}},
			findings: []harness.Finding{
				{Repository: "example/one", Kind: "failed-run", Status: harness.FindingOpen},
				{Repository: "example/two", Kind: "failed-run", Status: harness.FindingOpen},
				{Repository: "example/three", Kind: "testing-issue", Status: harness.FindingResolved},
			},
			want: Summary{RepositoryCount: 3, FailedCount: 2, Health: "attention"},
		},
		{
			name: "only pending actions need review",
			actions: []harness.ActionItem{
				{State: harness.ActionPending},
				{State: harness.ActionPending},
				{State: harness.ActionApproved},
				{State: harness.ActionRejected},
				{State: harness.ActionAcknowledged},
			},
			want: Summary{NeedsReviewCount: 2, Health: "healthy"},
		},
		{
			name:     "active executions add to observed in progress runs",
			snapshot: snapshot.Snapshot{InProgressRuns: []snapshot.WorkflowRun{{ID: 1}, {ID: 2}}},
			executions: []execution.Projection{
				{Status: "running"},
				{Status: "queued"},
				{Status: "retrying"},
				{Status: "success"},
				{Status: "error"},
				{Status: "cancelled"},
			},
			want: Summary{InProgressCount: 5, Health: "healthy"},
		},
	} {
		t.Run(tc.name, func(t *testing.T) {
			repo := harnessRepository{
				repository: repository{snapshot: tc.snapshot, err: tc.snapshotErr},
				findings:   tc.findings, actions: tc.actions,
			}

			view, err := New(repo, executionFixture{items: tc.executions}).Current(t.Context())
			if err != nil {
				t.Fatalf("Current: %v", err)
			}

			if view.Summary != tc.want {
				t.Errorf("summary = %+v, want %+v", view.Summary, tc.want)
			}
		})
	}
}

func TestNoSnapshotReturnsStartingView(t *testing.T) {
	view, err := New(repository{err: ErrNoSnapshot}).Current(t.Context())
	if err != nil {
		t.Fatalf("Current() failed: %v", err)
	}

	if view.Summary.Health != "starting" {
		t.Fatalf("health=%q, want starting", view.Summary.Health)
	}
}
