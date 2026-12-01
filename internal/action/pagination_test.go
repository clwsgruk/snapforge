package action

import (
	"context"
	"encoding/json"
	"errors"
	"fmt"
	"slices"
	"testing"
	"time"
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

	rows := make([]participationComment, 100)
	for i := range rows {
		rows[i].User.Login = "other"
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

			written, err := newTestNotifier(t, github, time.Date(2026, 9, 5, 0, 0, 0, 0, time.UTC)).postFYI(t.Context(), notificationCandidate{Repository: "snapcrafters/example", Number: 42, Kind: "pull-request"})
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

	rows := make([]participationComment, 100)
	for i := range rows {
		rows[i].User.Login = "other"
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

	written, err := newTestNotifier(t, github, time.Date(2026, 9, 5, 0, 0, 0, 0, time.UTC)).postFYI(t.Context(), notificationCandidate{Repository: "snapcrafters/example", Number: 42, Kind: "issue"})
	if !errors.Is(err, errParticipationPageLimit) {
		t.Errorf("postFYI error = %v, want %v", err, errParticipationPageLimit)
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

type participationPage struct {
	count   int
	matched bool
	err     error
}

func TestParticipationScan(t *testing.T) {
	tests := []struct {
		name        string
		pages       []participationPage
		canceled    bool
		wantMatched bool
		wantErr     error
		wantPaths   []string
	}{
		{
			name:      "short first page",
			pages:     []participationPage{{count: 99}},
			wantPaths: []string{"comments?per_page=100"},
		},
		{
			name:      "full then empty",
			pages:     []participationPage{{count: 100}, {}},
			wantPaths: []string{"comments?per_page=100", "comments?per_page=100&page=2"},
		},
		{
			name:        "first page match",
			pages:       []participationPage{{count: 100, matched: true}},
			wantMatched: true,
			wantPaths:   []string{"comments?per_page=100"},
		},
		{
			name:        "later match",
			pages:       []participationPage{{count: 100}, {count: 1, matched: true}},
			wantMatched: true,
			wantPaths:   []string{"comments?per_page=100", "comments?per_page=100&page=2"},
		},
		{
			name:      "read failure",
			pages:     []participationPage{{err: errUnexpectedGitHubGET}},
			wantErr:   errUnexpectedGitHubGET,
			wantPaths: []string{"comments?per_page=100"},
		},
		{
			name:     "canceled before read",
			canceled: true,
			wantErr:  context.Canceled,
		},
	}
	for _, test := range tests {
		t.Run(test.name, func(t *testing.T) {
			ctx, cancel := context.WithCancel(t.Context())
			defer cancel()

			if test.canceled {
				cancel()
			}

			var paths []string

			matched, err := (&notifier{}).scanParticipation(ctx, "comments", func(path string) (int, bool, error) {
				index := len(paths)
				paths = append(paths, path)

				if index >= len(test.pages) {
					return 0, false, errUnexpectedGitHubGET
				}

				page := test.pages[index]

				return page.count, page.matched, page.err
			})
			if matched != test.wantMatched {
				t.Errorf("matched = %t, want %t", matched, test.wantMatched)
			}

			if !errors.Is(err, test.wantErr) {
				t.Errorf("scan error = %v, want %v", err, test.wantErr)
			}

			if !slices.Equal(paths, test.wantPaths) {
				t.Errorf("paths = %v, want %v", paths, test.wantPaths)
			}
		})
	}
}
