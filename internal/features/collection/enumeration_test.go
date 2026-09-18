package collection

import (
	"context"
	"encoding/json"
	"fmt"
	"io"
	"slices"
	"testing"
)

type inventoryResponse struct {
	value any
	err   error
}

type inventoryGateway struct {
	responses map[string]inventoryResponse
	paths     []string
}

func (g *inventoryGateway) Get(_ context.Context, path string, target any) error {
	g.paths = append(g.paths, path)

	response, ok := g.responses[path]
	if !ok {
		return fmt.Errorf("%w: unexpected inventory request %s", io.ErrUnexpectedEOF, path)
	}

	if response.err != nil {
		return response.err
	}

	data, err := json.Marshal(response.value)
	if err != nil {
		return err
	}

	return json.Unmarshal(data, target)
}

func (*inventoryGateway) JobLog(context.Context, string, string) (string, error) {
	return "", io.ErrUnexpectedEOF
}

func TestRepositoryInventoryCompleteness(t *testing.T) {
	const repo = "snapcrafters/example"

	workflowPath := "repos/" + repo + "/actions/workflows?per_page=100"
	prPath := "repos/" + repo + "/pulls?state=open&per_page=100"

	for _, test := range []struct {
		name            string
		resource        string
		fullPages       int
		lastPageMatches bool
		failPage        int
		wantRetained    bool
		wantComplete    bool
		wantErrors      int
	}{
		{name: "PR second page", resource: "prs", fullPages: 1, lastPageMatches: true, wantRetained: true, wantComplete: true},
		{name: "PR absent after complete scan", resource: "prs", fullPages: 1, wantComplete: true},
		{name: "PR failed second page", resource: "prs", fullPages: 1, failPage: 2, wantRetained: true, wantErrors: 1},
		{name: "PR failed first page", resource: "prs", failPage: 1, wantRetained: true, wantErrors: 1},
		{name: "PR full page bound", resource: "prs", fullPages: inventoryPageLimit, wantRetained: true, wantErrors: 1},
		{name: "workflow second page", resource: "workflows", fullPages: 1, lastPageMatches: true, wantRetained: true, wantComplete: true},
		{name: "workflow absent after complete scan", resource: "workflows", fullPages: 1, wantComplete: true},
		{name: "workflow failed second page", resource: "workflows", fullPages: 1, failPage: 2, wantRetained: true, wantErrors: 1},
		{name: "workflow full page bound", resource: "workflows", fullPages: inventoryPageLimit, wantRetained: true, wantErrors: 1},
	} {
		t.Run(test.name, func(t *testing.T) {
			gateway := &inventoryGateway{responses: map[string]inventoryResponse{
				"repos/" + repo: {value: map[string]any{}},
				workflowPath:    {value: map[string]any{"workflows": []any{map[string]any{"id": 777, "name": "Other"}}}},
				"repos/" + repo + "/issues?state=open&labels=testing&per_page=100": {value: []any{}},
				prPath: {value: []any{map[string]any{"number": 777}}},
				"repos/" + repo + "/actions/runs?per_page=20": {value: map[string]any{"workflow_runs": []any{map[string]any{
					"id": 123, "workflow_id": 777, "event": "pull_request", "path": ".github/workflows/pull-request.yml", "conclusion": "failure", "pull_requests": []any{map[string]any{"number": 777}},
				}}}},
			}}

			basePath := prPath
			if test.resource == "workflows" {
				basePath = workflowPath
			}

			pageCount := min(test.fullPages+1, inventoryPageLimit)
			if test.failPage != 0 {
				pageCount = test.failPage
			}

			var pagePaths []string

			for page := 1; page <= pageCount; page++ {
				path := basePath
				if page > 1 {
					path += fmt.Sprintf("&page=%d", page)
				}

				pagePaths = append(pagePaths, path)

				var items []any

				if page <= test.fullPages {
					for i := range inventoryPageSize {
						items = append(items, map[string]any{"id": 10000 + page*100 + i, "number": 10000 + page*100 + i, "name": "Other"})
					}
				} else if test.lastPageMatches {
					items = []any{map[string]any{"id": 777, "number": 777, "name": "Other"}}
				}

				var value any = items
				if test.resource == "workflows" {
					value = map[string]any{"workflows": items}
				}

				response := inventoryResponse{value: value}
				if page == test.failPage {
					response.err = io.ErrUnexpectedEOF
				}

				gateway.responses[path] = response
			}

			var errorsFound []any

			facts, err := New(gateway, nil).collectRepository(t.Context(), "example", Options{RunsPerRepository: 20}, "now", &errorsFound)
			if err != nil {
				t.Fatalf("collectRepository(): %v", err)
			}

			var ids []string
			for _, value := range facts.failedRuns {
				ids = append(ids, text(value.(map[string]any)["id"]))
			}

			var wantIDs []string
			if test.wantRetained {
				wantIDs = []string{"123"}
			}

			if !slices.Equal(ids, wantIDs) {
				t.Errorf("failed run IDs = %v, want %v", ids, wantIDs)
			}

			if test.resource == "prs" && facts.pullRequestsScanned != test.wantComplete {
				t.Errorf("PR scan complete = %t, want %t", facts.pullRequestsScanned, test.wantComplete)
			}

			if test.resource == "workflows" && facts.workflowsScanned != test.wantComplete {
				t.Errorf("workflow scan complete = %t, want %t", facts.workflowsScanned, test.wantComplete)
			}

			if len(errorsFound) != test.wantErrors {
				t.Errorf("collector errors = %v, want count %d", errorsFound, test.wantErrors)
			}

			var observedPages []string

			for _, path := range gateway.paths {
				if path == basePath || slices.Contains(pagePaths, path) {
					observedPages = append(observedPages, path)
				}

				if _, ok := gateway.responses[path]; !ok {
					t.Errorf("unexpected request %q", path)
				}
			}

			if !slices.Equal(observedPages, pagePaths) {
				t.Errorf("inventory requests = %v, want %v", observedPages, pagePaths)
			}
		})
	}
}
