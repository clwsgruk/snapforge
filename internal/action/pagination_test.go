package action

import (
	"encoding/json"
	"errors"
	"fmt"
	"slices"
	"testing"
	"time"

	"github.com/clwsgruk/snapforge/internal/notification"
)

func TestParticipationOnLaterPagesPreventsNotification(t *testing.T) {
	issue := "repos/snapcrafters/example/issues/42"
	pull := "repos/snapcrafters/example/pulls/42"
	comments := issue + "/comments"
	reviews := pull + "/reviews"
	tests := []struct {
		name, endpoint string
		secondPage     string
		wantErr        error
		wantGets       []string
	}{
		{
			name:       "later comment participation",
			endpoint:   comments,
			secondPage: `[{"user":{"login":"jnsgruk"}}]`,
			wantGets:   []string{issue, comments + "?per_page=100", comments + "?per_page=100&page=2"},
		},
		{
			name:     "later comment unavailable",
			endpoint: comments,
			wantErr:  errUnexpectedGitHubGET,
			wantGets: []string{issue, comments + "?per_page=100", comments + "?per_page=100&page=2"},
		},
		{
			name:       "later review participation",
			endpoint:   reviews,
			secondPage: `[{"user":{"login":"jnsgruk"}}]`,
			wantGets:   []string{issue, comments + "?per_page=100", pull + "/requested_reviewers", reviews + "?per_page=100", reviews + "?per_page=100&page=2"},
		},
		{
			name:     "later review unavailable",
			endpoint: reviews,
			wantErr:  errUnexpectedGitHubGET,
			wantGets: []string{issue, comments + "?per_page=100", pull + "/requested_reviewers", reviews + "?per_page=100", reviews + "?per_page=100&page=2"},
		},
	}

	rows := make([]map[string]any, 100)
	for i := range rows {
		rows[i] = map[string]any{"user": map[string]any{"login": "other"}}
	}

	data, err := json.Marshal(rows)
	if err != nil {
		t.Fatalf("encode pagination fixture: %v", err)
	}

	for _, test := range tests {
		t.Run(test.name, func(t *testing.T) {
			github := &fakeGitHub{responses: map[string]string{issue: `{"created_at":"2026-09-01T00:00:00Z","user":{"login":"other"}}`, comments + "?per_page=100": "[]", reviews + "?per_page=100": "[]", pull + "/requested_reviewers": `{"users":[]}`}}

			github.responses[test.endpoint+"?per_page=100"] = string(data)
			if test.secondPage != "" {
				github.responses[test.endpoint+"?per_page=100&page=2"] = test.secondPage
			}

			written, err := newTestNotifier(t, github, time.Date(2026, 9, 5, 0, 0, 0, 0, time.UTC)).postFYI(t.Context(), notification.Candidate{Repository: "snapcrafters/example", Number: 42, Kind: "pull-request"})
			if !errors.Is(err, test.wantErr) {
				t.Errorf("postFYI error = %v, want %v", err, test.wantErr)
			}

			if written {
				t.Error("written = true, want false")
			}

			if len(github.posts) != 0 {
				t.Errorf("posts = %v, want none", github.posts)
			}

			if !slices.Equal(github.gets, test.wantGets) {
				t.Errorf("GETs = %v, want %v", github.gets, test.wantGets)
			}
		})
	}
}

func TestPaginationBoundFailsClosed(t *testing.T) {
	issue := "repos/snapcrafters/example/issues/42"
	endpoint := issue + "/comments"

	rows := make([]map[string]any, 100)
	for i := range rows {
		rows[i] = map[string]any{"user": map[string]any{"login": "other"}}
	}

	data, err := json.Marshal(rows)
	if err != nil {
		t.Fatalf("encode pagination fixture: %v", err)
	}

	github := &fakeGitHub{responses: map[string]string{issue: `{"created_at":"2026-09-01T00:00:00Z","user":{"login":"other"}}`}}
	wantGets := []string{issue}

	for page := 1; page <= 100; page++ {
		path := endpoint + "?per_page=100"
		if page > 1 {
			path += fmt.Sprintf("&page=%d", page)
		}

		github.responses[path] = string(data)
		wantGets = append(wantGets, path)
	}

	written, err := newTestNotifier(t, github, time.Date(2026, 9, 5, 0, 0, 0, 0, time.UTC)).postFYI(t.Context(), notification.Candidate{Repository: "snapcrafters/example", Number: 42, Kind: "issue"})
	if !errors.Is(err, notification.ErrPageLimit) {
		t.Errorf("postFYI error = %v, want %v", err, notification.ErrPageLimit)
	}

	if written {
		t.Error("written = true, want false on page exhaustion")
	}

	if len(github.posts) != 0 {
		t.Errorf("posts = %v, want none on page exhaustion", github.posts)
	}

	if !slices.Equal(github.gets, wantGets) {
		t.Errorf("GETs = %v, want %v", github.gets, wantGets)
	}
}
