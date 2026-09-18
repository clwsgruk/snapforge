package notification

import (
	"encoding/json"
	"fmt"
	"strings"
	"testing"
	"time"
)

func TestParticipationOnLaterPagesPreventsNotification(t *testing.T) {
	for _, kind := range []string{"comments", "reviews"} {
		for _, failure := range []bool{false, true} {
			t.Run(fmt.Sprintf("%s/read-error=%t", kind, failure), func(t *testing.T) {
				issue := "repos/snapcrafters/example/issues/42"
				pull := "repos/snapcrafters/example/pulls/42"
				github := &fakeGitHub{responses: map[string]string{
					issue:                            `{"created_at":"2026-09-01T00:00:00Z","user":{"login":"other"}}`,
					issue + "/comments?per_page=100": "[]",
					pull + "/reviews?per_page=100":   "[]",
					pull + "/requested_reviewers":    `{"users":[]}`,
				}}

				endpoint := pull + "/" + kind
				if kind == "comments" {
					endpoint = issue + "/comments"
				}

				rows := make([]map[string]any, 100)
				for i := range rows {
					rows[i] = map[string]any{"user": map[string]string{"login": "other"}}
				}

				second := `[{"user":{"login":"jnsgruk"}}]`

				data, err := json.Marshal(rows)
				if err != nil {
					t.Fatalf("encode pagination fixture: %v", err)
				}

				github.responses[endpoint+"?per_page=100"] = string(data)
				if !failure {
					github.responses[endpoint+"?per_page=100&page=2"] = second
				}

				written, err := newTestNotifier(t, github, time.Date(2026, 9, 5, 0, 0, 0, 0, time.UTC)).Notify(t.Context(), Candidate{Repository: "snapcrafters/example", Number: 42, Kind: "pull-request"})
				if written || len(github.posts) != 0 || (err != nil) != failure {
					t.Fatalf("notification written=%t posts=%v error=%v", written, github.posts, err)
				}
			})
		}
	}
}

func TestPaginationBoundFailsClosed(t *testing.T) {
	n := &Notifier{}
	calls := 0

	matched, err := n.scanParticipation(t.Context(), "comments", func(string) (int, bool, error) {
		calls++

		return 100, false, nil
	})
	if matched || err == nil || !strings.Contains(err.Error(), "safety limit") || calls != 100 {
		t.Fatalf("bounded read matched=%t calls=%d error=%v", matched, calls, err)
	}
}
