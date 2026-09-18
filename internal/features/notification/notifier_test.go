package notification

import (
	"context"
	"encoding/json"
	"errors"
	"fmt"
	"testing"
	"time"
)

var errUnexpectedGitHubGET = errors.New("unexpected GitHub GET")

type fakeGitHub struct {
	responses map[string]string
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

	return nil
}

func newTestNotifier(t *testing.T, github *fakeGitHub, now time.Time) *Notifier {
	t.Helper()

	notifier, err := New(github, "jnsgruk")
	if err != nil {
		t.Fatalf("New() error = %v", err)
	}

	notifier.now = func() time.Time { return now }

	return notifier
}

func TestNotifyWaitsUntilCandidateIs24HoursOld(t *testing.T) {
	now := time.Date(2026, time.September, 4, 14, 0, 0, 0, time.UTC)
	endpoint := "repos/snapcrafters/example/issues/42"
	github := &fakeGitHub{responses: map[string]string{
		endpoint: `{"created_at":"2026-09-03T14:00:01Z","user":{"login":"someone-else"}}`,
	}}

	written, err := newTestNotifier(t, github, now).Notify(t.Context(), Candidate{
		Repository: "snapcrafters/example", Number: 42, Kind: "issue",
	})
	if err != nil {
		t.Fatalf("Notify() error = %v", err)
	}

	if written {
		t.Fatal("Notify() written = true, want false during cooldown")
	}

	if len(github.gets) != 1 {
		t.Fatalf("GitHub GETs = %v, want only candidate lookup during cooldown", github.gets)
	}

	if len(github.posts) != 0 {
		t.Fatalf("GitHub posts = %v, want none during cooldown", github.posts)
	}
}

func TestNotifyAllowsCommentAt24HourBoundary(t *testing.T) {
	now := time.Date(2026, time.September, 4, 14, 0, 0, 0, time.UTC)
	endpoint := "repos/snapcrafters/example/issues/42"
	github := &fakeGitHub{responses: map[string]string{
		endpoint:                            `{"created_at":"2026-09-03T14:00:00Z","user":{"login":"someone-else"}}`,
		endpoint + "/comments?per_page=100": `[]`,
	}}

	written, err := newTestNotifier(t, github, now).Notify(t.Context(), Candidate{
		Repository: "snapcrafters/example", Number: 42, Kind: "issue",
	})
	if err != nil {
		t.Fatalf("Notify() error = %v", err)
	}

	if !written {
		t.Fatal("Notify() written = false, want true at cooldown boundary")
	}

	if len(github.posts) != 1 {
		t.Fatalf("GitHub posts = %v, want one", github.posts)
	}

	if github.posts[0].method != "POST" || github.posts[0].path != endpoint+"/comments" {
		t.Fatalf("GitHub post = %#v, want POST to issue comments", github.posts[0])
	}

	body, ok := github.posts[0].body.(map[string]string)
	if !ok || body["body"] != "FYI @jnsgruk" {
		t.Fatalf("GitHub post body = %#v, want FYI mention", github.posts[0].body)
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
	}{
		{name: "issue author", kind: "issue", item: `{"created_at":"` + createdAt + `","user":{"login":"JNSGRUK"}}`, comments: `[]`},
		{name: "issue body mention", kind: "issue", item: `{"created_at":"` + createdAt + `","user":{"login":"other"},"body":"cc @jnsgruk"}`, comments: `[]`},
		{name: "assignee", kind: "issue", item: `{"created_at":"` + createdAt + `","user":{"login":"other"},"assignees":[{"login":"jnsgruk"}]}`, comments: `[]`},
		{name: "comment author", kind: "issue", item: `{"created_at":"` + createdAt + `","user":{"login":"other"}}`, comments: `[{"user":{"login":"jnsgruk"}}]`},
		{name: "comment mention", kind: "issue", item: `{"created_at":"` + createdAt + `","user":{"login":"other"}}`, comments: `[{"user":{"login":"other"},"body":"asked @JNSGRUK"}]`},
		{name: "requested reviewer", kind: "pull-request", item: `{"created_at":"` + createdAt + `","user":{"login":"other"}}`, comments: `[]`, reviewers: `{"users":[{"login":"jnsgruk"}]}`, reviews: `[]`},
		{name: "submitted review", kind: "pull-request", item: `{"created_at":"` + createdAt + `","user":{"login":"other"}}`, comments: `[]`, reviewers: `{"users":[]}`, reviews: `[{"user":{"login":"JNSGRUK"}}]`},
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

			written, err := newTestNotifier(t, github, now).Notify(t.Context(), Candidate{
				Repository: "snapcrafters/example", Number: 42, Kind: test.kind,
			})
			if err != nil {
				t.Fatalf("Notify() error = %v", err)
			}

			if written {
				t.Fatal("Notify() written = true, want false for existing participation")
			}

			if len(github.posts) != 0 {
				t.Fatalf("GitHub posts = %v, want none", github.posts)
			}
		})
	}
}
