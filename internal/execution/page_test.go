package execution

import (
	"path/filepath"
	"slices"
	"strconv"
	"testing"
	"time"

	"github.com/dbos-inc/dbos-transact-golang/dbos"
)

func pageTreeWorkflow(ctx dbos.Context, input string) (string, error) {
	for _, suffix := range []string{"first", "second"} {
		handle, err := dbos.RunWorkflow(ctx, echoWorkflow, input, dbos.WithWorkflowID(input+":"+suffix))
		if err != nil {
			return "", err
		}

		if _, err := handle.GetResult(dbos.WithHandleTimeout(5 * time.Second)); err != nil {
			return "", err
		}
	}

	return input, nil
}

func TestListPagePaginatesParentRunsInRepository(t *testing.T) {
	engine := newExecutionTestEngine(t, Config{DatabasePath: filepath.Join(t.TempDir(), "monitor.db"), ApplicationVersion: "test-page"})
	dbos.RegisterWorkflow(engine.Context(), echoWorkflow, dbos.WithWorkflowName("test.page-echo"))
	dbos.RegisterWorkflow(engine.Context(), pageTreeWorkflow, dbos.WithWorkflowName("test.page-tree"))
	dbos.RegisterWorkflow(engine.Context(), failingWorkflow, dbos.WithWorkflowName("test.page-failure"))

	if err := engine.Launch(); err != nil {
		t.Fatalf("launch page engine: %v", err)
	}

	attributes, err := Attributes("example/repo", "repository-scan", "")
	if err != nil {
		t.Fatalf("create attributes: %v", err)
	}

	for _, id := range []string{"page-run-1", "page-run-2"} {
		handle, err := dbos.RunWorkflow(engine.Context(), echoWorkflow, id, dbos.WithWorkflowID(id), dbos.WithWorkflowAttributes(attributes))
		if err != nil {
			t.Fatalf("start %s: %v", id, err)
		}

		if _, err := handle.GetResult(dbos.WithHandleTimeout(5 * time.Second)); err != nil {
			t.Fatalf("complete %s: %v", id, err)
		}
		// The SDK orders by creation time; separate fixtures across millisecond ticks.
		time.Sleep(2 * time.Millisecond)
	}

	tree, err := dbos.RunWorkflow(engine.Context(), pageTreeWorkflow, "page-run-3", dbos.WithWorkflowID("page-run-3"), dbos.WithWorkflowAttributes(attributes))
	if err != nil {
		t.Fatalf("start parent tree: %v", err)
	}

	if _, err := tree.GetResult(dbos.WithHandleTimeout(5 * time.Second)); err != nil {
		t.Fatalf("complete parent tree: %v", err)
	}

	time.Sleep(2 * time.Millisecond)

	failed, err := dbos.RunWorkflow(engine.Context(), failingWorkflow, retryInput{Value: "failed"}, dbos.WithWorkflowID("page-run-4"), dbos.WithWorkflowAttributes(attributes))
	if err != nil {
		t.Fatalf("start latest failed root: %v", err)
	}

	if _, err := failed.GetResult(dbos.WithHandleTimeout(5 * time.Second)); err == nil {
		t.Fatal("latest fixture unexpectedly succeeded")
	}

	for _, tc := range []struct {
		name     string
		query    PageQuery
		wantIDs  []string
		wantMore bool
	}{
		{name: "completed first", query: PageQuery{Filter: RunFilterCompleted, Limit: 2}, wantIDs: []string{"page-run-3", "page-run-2"}, wantMore: true},
		{name: "completed final", query: PageQuery{Filter: RunFilterCompleted, Offset: 2, Limit: 2}, wantIDs: []string{"page-run-1"}},
		{name: "completed beyond", query: PageQuery{Filter: RunFilterCompleted, Offset: 3, Limit: 2}},
		{name: "failed", query: PageQuery{Filter: RunFilterFailed, Limit: 2}, wantIDs: []string{"page-run-4"}},
		{name: "all first", query: PageQuery{Filter: RunFilterAll, Limit: 2}, wantIDs: []string{"page-run-4", "page-run-3"}, wantMore: true},
		{name: "all final", query: PageQuery{Filter: RunFilterAll, Offset: 2, Limit: 2}, wantIDs: []string{"page-run-2", "page-run-1"}},
	} {
		t.Run(tc.name, func(t *testing.T) {
			page, err := engine.ListPage(tc.query)
			if err != nil {
				t.Fatalf("ListPage(): %v", err)
			}

			var ids []string
			for _, run := range page.Runs {
				ids = append(ids, run.Root.ID)
				if run.Root.ID == "page-run-3" {
					if len(run.Executions) != 3 {
						t.Fatalf("tree execution count = %d, want root and two children", len(run.Executions))
					}

					var descendants []string
					for _, execution := range run.Executions {
						descendants = append(descendants, execution.ID)
					}

					if descendants[0] != "page-run-3" {
						t.Errorf("tree first execution = %q, want root", descendants[0])
					}

					slices.Sort(descendants)

					if !slices.Equal(descendants, []string{"page-run-3", "page-run-3:first", "page-run-3:second"}) {
						t.Errorf("tree identities = %v", descendants)
					}

					if run.Executions[2].CreatedAt.Before(run.Executions[1].CreatedAt) {
						t.Errorf("descendants are not ordered by creation: %+v", run.Executions)
					}

					for _, child := range run.Executions[1:] {
						if child.ParentID != "page-run-3" {
							t.Errorf("child %s parent = %s", child.ID, child.ParentID)
						}
					}
				}
			}

			if !slices.Equal(ids, tc.wantIDs) {
				t.Errorf("root IDs = %v, want %v", ids, tc.wantIDs)
			}

			if page.HasMore != tc.wantMore {
				t.Errorf("hasMore = %v, want %v", page.HasMore, tc.wantMore)
			}

			if page.Offset != tc.query.Offset || page.Limit != tc.query.Limit {
				t.Errorf("pagination echo = %d/%d, want %d/%d", page.Offset, page.Limit, tc.query.Offset, tc.query.Limit)
			}

			if page.Latest == nil {
				t.Fatal("latest root absent")
			}

			if page.Latest.Root.ID != "page-run-4" || page.Latest.Status != "failed" {
				t.Errorf("latest = %+v, want failed latest root independent of filter", page.Latest)
			}
		})
	}
}

func TestAggregateRunStatusMixedPrecedence(t *testing.T) {
	for _, tc := range []struct {
		name     string
		statuses []string
		want     string
	}{
		{name: "empty", want: "unknown"},
		{name: "unknown alone", statuses: []string{"succeeded", "unknown"}, want: "unknown"},
		{name: "failure before unknown", statuses: []string{"failed", "unknown"}, want: "failed"},
		{name: "failure before cancellation", statuses: []string{"cancelled", "failed"}, want: "failed"},
		{name: "cancellation before unknown", statuses: []string{"unknown", "cancelled"}, want: "cancelled"},
		{name: "active before failure", statuses: []string{"failed", "running"}, want: "in-flight"},
		{name: "queued before cancellation", statuses: []string{"cancelled", "queued"}, want: "in-flight"},
		{name: "retry before failure", statuses: []string{"retrying", "failed"}, want: "in-flight"},
	} {
		t.Run(tc.name, func(t *testing.T) {
			var executions []Projection
			for i, status := range tc.statuses {
				executions = append(executions, Projection{ID: strconv.Itoa(i), Status: status})
			}

			if got := aggregateRunStatus(executions); got != tc.want {
				t.Errorf("aggregateRunStatus(%v) = %q, want %q", tc.statuses, got, tc.want)
			}
		})
	}
}
