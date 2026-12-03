package scan

import (
	"encoding/json"
	"fmt"
	"strconv"
	"testing"
	"time"

	"github.com/clwsgruk/snapforge/internal/observation"
)

// The repository inventory can list every thread even when conversation reads fail.
// Only positively eligible items should survive projection with an FYI flag.
func TestObserveFYIPublishesOnlyVerifiedUnattendedThreads(t *testing.T) {
	const repo = "snapcrafters/example"

	now := time.Date(2026, 12, 3, 12, 0, 0, 0, time.UTC)
	responses := map[string]inventoryResponse{}

	var issues, pulls []any

	for i, kind := range []string{"issue", "pull-request", "pull-request", "pull-request", "issue", "issue"} {
		number := i + 1
		created := now.Add(-48 * time.Hour).Format(time.RFC3339)
		item := map[string]any{"number": number, "created_at": created, "state": "open"}
		// Injecting a field in the upstream item cannot manufacture eligibility.
		row := map[string]any{"number": json.Number(strconv.Itoa(number)), "created_at": created, "fyi_eligible": true}
		issue := fmt.Sprintf("repos/%s/issues/%d", repo, number)
		responses[issue] = inventoryResponse{value: item}
		comments := []any{}

		switch number {
		case 2:
			item["user"] = map[string]any{"login": "clwsgruk"}
		case 3:
			comments = append(comments, map[string]any{"user": map[string]any{"login": "JNSGRUK"}})
		case 4:
			pull := fmt.Sprintf("repos/%s/pulls/%d", repo, number)
			responses[pull+"/requested_reviewers"] = inventoryResponse{value: map[string]any{}}
			responses[pull+"/reviews?per_page=100"] = inventoryResponse{value: []any{}}
			responses[pull+"/comments?per_page=100"] = inventoryResponse{value: []any{map[string]any{"user": map[string]any{"login": "jnsgruk"}}}}
		case 6:
			comments = append(comments, map[string]any{"body": "Already flagged for @Snapcrafters/Reviewers."})
		}

		if number != 5 {
			responses[issue+"/comments?per_page=100"] = inventoryResponse{value: comments}
		}

		if kind == "issue" {
			issues = append(issues, row)
		} else {
			pulls = append(pulls, row)
		}
	}

	service := New(&inventoryGateway{responses: responses})
	service.observeFYI(t.Context(), repo, "issue", issues, now)
	service.observeFYI(t.Context(), repo, "pull-request", pulls, now)

	observed := observation.Observation{}
	if err := convertJSON(map[string]any{"testing_issues": issues, "open_pull_requests": pulls}, &observed); err != nil {
		t.Fatal(err)
	}

	if len(observed.TestingIssues) != 3 || !observed.TestingIssues[0].FYIEligible || observed.TestingIssues[1].FYIEligible || observed.TestingIssues[2].FYIEligible {
		t.Fatalf("unexpected testing issue eligibility: %+v", observed.TestingIssues)
	}

	for _, pr := range observed.PullRequests {
		if pr.FYIEligible {
			t.Errorf("participating PR %d proposed an FYI", pr.Number)
		}
	}
}
