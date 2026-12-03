package action

import (
	"context"
	"encoding/json"
	"errors"
	"fmt"
	"slices"
	"testing"
	"time"

	"github.com/clwsgruk/snapforge/internal/notification"

	"github.com/clwsgruk/snapforge/internal/operation"
)

var (
	errUnexpectedGitHubGET = errors.New("unexpected GitHub GET")
	errNotificationGateway = errors.New("notification gateway unavailable")
)

type fakeGitHub struct {
	responses map[string]string
	getErrors map[string]error
	postErr   error
	gets      []string
	posts     []fakePost
}

type fakePost struct {
	method string
	path   string
	body   any
}

func (f *fakeGitHub) Get(_ context.Context, path string, target any) error {
	f.gets = append(f.gets, path)

	if err := f.getErrors[path]; err != nil {
		return err
	}

	payload, ok := f.responses[path]
	if !ok {
		return fmt.Errorf("%w: %s", errUnexpectedGitHubGET, path)
	}

	unmarshalErr := json.Unmarshal([]byte(payload), target)
	if unmarshalErr != nil {
		return fmt.Errorf("decode fake GitHub response: %w", unmarshalErr)
	}

	return nil
}

func (f *fakeGitHub) Do(_ context.Context, method, path string, body any) error {
	f.posts = append(f.posts, fakePost{method: method, path: path, body: body})

	return f.postErr
}

func newTestNotifier(t *testing.T, github *fakeGitHub, now time.Time) *notifier {
	t.Helper()

	notifier, err := newNotifier(github, "jnsgruk")
	if err != nil {
		t.Fatalf("New() error = %v", err)
	}

	notifier.now = func() time.Time { return now }

	return notifier
}

func TestNotifyCooldown(t *testing.T) {
	now := time.Date(2026, time.September, 4, 14, 0, 0, 0, time.UTC)
	endpoint := "repos/snapcrafters/example/issues/42"

	tests := []struct {
		name        string
		createdAt   time.Time
		wantWritten bool
		wantGets    []string
	}{
		{
			name:     "missing timestamp",
			wantGets: []string{endpoint},
		},
		{
			name:      "future timestamp",
			createdAt: now.Add(time.Second),
			wantGets:  []string{endpoint},
		},
		{
			name:      "one second before cooldown",
			createdAt: now.Add(-operation.FYICooldown + time.Second),
			wantGets:  []string{endpoint},
		},
		{
			name:        "exact cooldown boundary",
			createdAt:   now.Add(-operation.FYICooldown),
			wantWritten: true,
			wantGets:    []string{endpoint, endpoint + "/comments?per_page=100"},
		},
		{
			name:        "older candidate",
			createdAt:   now.Add(-2 * operation.FYICooldown),
			wantWritten: true,
			wantGets:    []string{endpoint, endpoint + "/comments?per_page=100"},
		},
	}
	for _, test := range tests {
		t.Run(test.name, func(t *testing.T) {
			item := map[string]any{"created_at": test.createdAt, "user": map[string]any{"login": "someone-else"}}

			data, err := json.Marshal(item)
			if err != nil {
				t.Fatalf("encode candidate: %v", err)
			}

			github := &fakeGitHub{responses: map[string]string{endpoint: string(data), endpoint + "/comments?per_page=100": "[]"}}

			written, err := newTestNotifier(t, github, now).postFYI(t.Context(), notification.Candidate{Repository: "snapcrafters/example", Number: 42, Kind: "issue"})
			if err != nil {
				t.Fatalf("postFYI error = %v", err)
			}

			if written != test.wantWritten {
				t.Errorf("written = %t, want %t", written, test.wantWritten)
			}

			if !slices.Equal(github.gets, test.wantGets) {
				t.Errorf("GETs = %v, want %v", github.gets, test.wantGets)
			}

			wantPosts := 0
			if test.wantWritten {
				wantPosts = 1
			}

			if len(github.posts) != wantPosts {
				t.Fatalf("posts = %v, want %d", github.posts, wantPosts)
			}

			if wantPosts == 1 {
				post := github.posts[0]
				if post.method != "POST" {
					t.Errorf("method = %q, want POST", post.method)
				}

				if post.path != endpoint+"/comments" {
					t.Errorf("path = %q, want %q", post.path, endpoint+"/comments")
				}

				body, ok := post.body.(map[string]string)
				if !ok {
					t.Fatalf("post body = %T, want map[string]string", post.body)
				}

				if body["body"] != "FYI @jnsgruk" || len(body) != 1 {
					t.Errorf("body = %v, want only body=FYI @jnsgruk", body)
				}
			}
		})
	}
}

func TestNotifySkipsExistingParticipation(t *testing.T) {
	now := time.Date(2026, time.September, 4, 14, 0, 0, 0, time.UTC)
	createdAt := "2026-09-02T14:00:00Z"

	tests := []struct {
		name      string
		kind      string
		item      string
		comments  string
		reviewers string
		reviews   string
		wantGets  []string
	}{
		{
			name:     "issue author",
			kind:     "issue",
			item:     `{"created_at":"` + createdAt + `","user":{"login":"JNSGRUK"}}`,
			comments: `[]`,
			wantGets: []string{"repos/snapcrafters/example/issues/42"},
		},
		{
			name:     "issue body mention",
			kind:     "issue",
			item:     `{"created_at":"` + createdAt + `","user":{"login":"other"},"body":"cc @jnsgruk"}`,
			comments: `[]`,
			wantGets: []string{"repos/snapcrafters/example/issues/42"},
		},
		{
			name:     "assignee",
			kind:     "issue",
			item:     `{"created_at":"` + createdAt + `","user":{"login":"other"},"assignees":[{"login":"jnsgruk"}]}`,
			comments: `[]`,
			wantGets: []string{"repos/snapcrafters/example/issues/42"},
		},
		{
			name:     "comment author",
			kind:     "issue",
			item:     `{"created_at":"` + createdAt + `","user":{"login":"other"}}`,
			comments: `[{"user":{"login":"jnsgruk"}}]`,
			wantGets: []string{"repos/snapcrafters/example/issues/42", "repos/snapcrafters/example/issues/42/comments?per_page=100"},
		},
		{
			name:     "comment mention",
			kind:     "issue",
			item:     `{"created_at":"` + createdAt + `","user":{"login":"other"}}`,
			comments: `[{"user":{"login":"other"},"body":"asked @JNSGRUK"}]`,
			wantGets: []string{"repos/snapcrafters/example/issues/42", "repos/snapcrafters/example/issues/42/comments?per_page=100"},
		},
		{
			name:      "requested reviewer",
			kind:      "pull-request",
			item:      `{"created_at":"` + createdAt + `","user":{"login":"other"}}`,
			comments:  `[]`,
			reviewers: `{"users":[{"login":"jnsgruk"}]}`,
			reviews:   `[]`,
			wantGets:  []string{"repos/snapcrafters/example/issues/42", "repos/snapcrafters/example/issues/42/comments?per_page=100", "repos/snapcrafters/example/pulls/42/requested_reviewers"},
		},
		{
			name:      "submitted review",
			kind:      "pull-request",
			item:      `{"created_at":"` + createdAt + `","user":{"login":"other"}}`,
			comments:  `[]`,
			reviewers: `{"users":[]}`,
			reviews:   `[{"user":{"login":"JNSGRUK"}}]`,
			wantGets:  []string{"repos/snapcrafters/example/issues/42", "repos/snapcrafters/example/issues/42/comments?per_page=100", "repos/snapcrafters/example/pulls/42/requested_reviewers", "repos/snapcrafters/example/pulls/42/reviews?per_page=100"},
		},
	}
	for _, test := range tests {
		t.Run(test.name, func(t *testing.T) {
			endpoint := "repos/snapcrafters/example/issues/42"

			github := &fakeGitHub{responses: map[string]string{
				endpoint:                            test.item,
				endpoint + "/comments?per_page=100": test.comments,
			}}
			if test.kind == "pull-request" {
				github.responses["repos/snapcrafters/example/pulls/42/requested_reviewers"] = test.reviewers
				github.responses["repos/snapcrafters/example/pulls/42/reviews?per_page=100"] = test.reviews
			}

			written, err := newTestNotifier(t, github, now).postFYI(t.Context(), notification.Candidate{
				Repository: "snapcrafters/example", Number: 42, Kind: test.kind,
			})
			if err != nil {
				t.Fatalf("postFYI() error = %v", err)
			}

			if written {
				t.Fatal("postFYI() written = true, want false for existing participation")
			}

			if !slices.Equal(github.gets, test.wantGets) {
				t.Errorf("GETs = %v, want %v", github.gets, test.wantGets)
			}

			if len(github.posts) != 0 {
				t.Fatalf("GitHub posts = %v, want none", github.posts)
			}
		})
	}
}

func TestNotifyOperationOutcomes(t *testing.T) {
	issue := "repos/snapcrafters/example/issues/42"
	comments := issue + "/comments?per_page=100"
	reviewers := "repos/snapcrafters/example/pulls/42/requested_reviewers"
	reviews := "repos/snapcrafters/example/pulls/42/reviews?per_page=100"
	unavailable := errNotificationGateway

	tests := []struct {
		name             string
		candidate        notification.Candidate
		failGet          string
		postErr, wantErr error
		wantWritten      bool
		wantGets         []string
		wantPosts        int
	}{
		{
			name:        "nonparticipating pull request",
			candidate:   notification.Candidate{Repository: "snapcrafters/example", Number: 42, Kind: "pull-request"},
			wantWritten: true,
			wantGets:    []string{issue, comments, reviewers, reviews, "repos/snapcrafters/example/pulls/42/comments?per_page=100"},
			wantPosts:   1,
		},
		{
			name:      "candidate read failure",
			candidate: notification.Candidate{Repository: "snapcrafters/example", Number: 42, Kind: "pull-request"},
			failGet:   issue,
			wantErr:   unavailable,
			wantGets:  []string{issue},
		},
		{
			name:      "comment read failure",
			candidate: notification.Candidate{Repository: "snapcrafters/example", Number: 42, Kind: "pull-request"},
			failGet:   comments,
			wantErr:   unavailable,
			wantGets:  []string{issue, comments},
		},
		{
			name:      "reviewer read failure",
			candidate: notification.Candidate{Repository: "snapcrafters/example", Number: 42, Kind: "pull-request"},
			failGet:   reviewers,
			wantErr:   unavailable,
			wantGets:  []string{issue, comments, reviewers},
		},
		{
			name:      "review read failure",
			candidate: notification.Candidate{Repository: "snapcrafters/example", Number: 42, Kind: "pull-request"},
			failGet:   reviews,
			wantErr:   unavailable,
			wantGets:  []string{issue, comments, reviewers, reviews},
		},
		{
			name:      "comment write failure",
			candidate: notification.Candidate{Repository: "snapcrafters/example", Number: 42, Kind: "issue"},
			postErr:   unavailable,
			wantErr:   unavailable,
			wantGets:  []string{issue, comments},
			wantPosts: 1,
		},
		{
			name:      "missing repository",
			candidate: notification.Candidate{Number: 42, Kind: "issue"},
			wantErr:   notification.ErrInvalidCandidate,
		},
		{
			name:      "missing number",
			candidate: notification.Candidate{Repository: "snapcrafters/example", Kind: "issue"},
			wantErr:   notification.ErrInvalidCandidate,
		},
		{
			name:      "unknown kind",
			candidate: notification.Candidate{Repository: "snapcrafters/example", Number: 42, Kind: "discussion"},
			wantErr:   notification.ErrInvalidCandidate,
		},
	}
	for _, test := range tests {
		t.Run(test.name, func(t *testing.T) {
			github := &fakeGitHub{responses: map[string]string{issue: `{"created_at":"2026-09-01T00:00:00Z","user":{"login":"other"}}`, comments: "[]", reviewers: `{"users":[]}`, reviews: "[]", "repos/snapcrafters/example/pulls/42/comments?per_page=100": "[]"}, getErrors: map[string]error{test.failGet: unavailable}, postErr: test.postErr}

			written, err := newTestNotifier(t, github, time.Date(2026, 9, 5, 0, 0, 0, 0, time.UTC)).postFYI(t.Context(), test.candidate)
			if !errors.Is(err, test.wantErr) {
				t.Errorf("postFYI error = %v, want %v", err, test.wantErr)
			}

			if written != test.wantWritten {
				t.Errorf("written = %t, want %t", written, test.wantWritten)
			}

			if !slices.Equal(github.gets, test.wantGets) {
				t.Errorf("GETs = %v, want %v", github.gets, test.wantGets)
			}

			if len(github.posts) != test.wantPosts {
				t.Fatalf("posts = %v, want %d", github.posts, test.wantPosts)
			}

			if test.wantPosts == 1 {
				post := github.posts[0]
				if post.method != "POST" || post.path != issue+"/comments" {
					t.Errorf("write = %s %s, want POST %s/comments", post.method, post.path, issue)
				}
			}
		})
	}
}

func TestAutomaticFYIChecksLiveTargetBeforePosting(t *testing.T) {
	t.Parallel()

	const (
		issue = "repos/snapcrafters/example/issues/42"
		pull  = "repos/snapcrafters/example/pulls/42"
	)

	now := time.Date(2026, time.September, 4, 14, 0, 0, 0, time.UTC)

	for _, test := range []struct {
		name, kind, state, pullResponse string
		wantWritten                     bool
		fail                            bool
	}{
		{name: "open issue", kind: "issue", state: "open", wantWritten: true},
		{name: "closed issue", kind: "issue", state: "closed"},
		{name: "missing issue state", kind: "issue"},
		{name: "failed live pull request read", kind: "pull-request", fail: true},
		{name: "open pull request", kind: "pull-request", pullResponse: `{"state":"open","merged":false}`, wantWritten: true},
		{name: "closed pull request", kind: "pull-request", pullResponse: `{"state":"closed","merged":false}`},
		{name: "merged pull request", kind: "pull-request", pullResponse: `{"state":"open","merged":true}`},
		{name: "missing merge status", kind: "pull-request", pullResponse: `{"state":"open"}`},
	} {
		t.Run(test.name, func(t *testing.T) {
			github := &fakeGitHub{responses: map[string]string{
				issue:                            fmt.Sprintf(`{"created_at":%q,"state":%q}`, now.Add(-operation.FYICooldown).Format(time.RFC3339), test.state),
				issue + "/comments?per_page=100": "[]",
				pull + "/requested_reviewers":    "{}",
				pull + "/reviews?per_page=100":   "[]",
				pull + "/comments?per_page=100":  "[]",
				pull:                             test.pullResponse,
			}}
			lastGET := issue

			var expectedErr error

			if test.kind == "pull-request" {
				lastGET = pull
			}

			if test.fail {
				github.getErrors = map[string]error{lastGET: errNotificationGateway}
				expectedErr = errNotificationGateway
			}

			written, err := newTestNotifier(t, github, now).postFYI(t.Context(), notification.Candidate{
				Repository: "snapcrafters/example", Number: 42, Kind: test.kind, RequireOpen: true,
			})
			if !errors.Is(err, expectedErr) || written != test.wantWritten || (len(github.posts) == 1) != test.wantWritten ||
				github.gets[len(github.gets)-1] != lastGET {
				t.Fatalf("FYI = %t, GETs=%v, POSTs=%v, err=%v", written, github.gets, github.posts, err)
			}
		})
	}
}
