package action

import (
	"context"
	"encoding/json"
	"errors"
	"strings"
	"testing"
	"time"

	"github.com/clwsgruk/snapforge/internal/databranch"
	"github.com/clwsgruk/snapforge/internal/operation"
)

type notificationTarget struct {
	createdAt time.Time
	comments  []map[string]any
	calls     []targetCall
	posted    any
}

func (f *notificationTarget) Get(_ context.Context, path string, target any) error {
	f.calls = append(f.calls, targetCall{method: "GET", path: path})

	var value any
	if strings.HasSuffix(path, "/comments") || strings.Contains(path, "/comments?") {
		value = f.comments
	} else {
		value = map[string]any{
			"created_at": f.createdAt, "state": "open", "user": map[string]any{"login": "another-user"},
			"body": "Testing issue", "assignees": []any{},
		}
	}

	encoded, err := json.Marshal(value)
	if err != nil {
		return err
	}

	return json.Unmarshal(encoded, target)
}

func (f *notificationTarget) Do(_ context.Context, method, path string, body any) error {
	f.calls = append(f.calls, targetCall{method: method, path: path})
	f.posted = body

	return nil
}

func notifyFixture() (databranch.Dashboard, Request) {
	dashboard, request := applyFixture(operation.ActionNotify)
	dashboard.PendingActions[0].Effect = &databranch.EffectBinding{IssueNumber: 7, IssueKind: "issue"}

	return dashboard, request
}

func TestExecuteNotifySkipsAnOperatorReplyAfterTheScan(t *testing.T) {
	for _, login := range []string{operation.OperatorActor, "clwsgruk"} {
		t.Run(login, func(t *testing.T) {
			dashboard, request := notifyFixture()
			target := &notificationTarget{
				createdAt: time.Now().Add(-48 * time.Hour),
				comments:  []map[string]any{{"user": map[string]any{"login": login}, "body": "Already investigating."}},
			}

			event, err := Execute(t.Context(), dashboard, request, Dependencies{GitHub: target})
			if err != nil || event.Outcome != operation.OutcomePolicyRefused || hasWriteCall(target.calls) {
				t.Fatalf("existing reply outcome %s, calls %+v, err %v", event.Outcome, target.calls, err)
			}
		})
	}
}

func TestExecuteNotifyHonoursIssueCreationCooldown(t *testing.T) {
	dashboard, request := notifyFixture()
	target := &notificationTarget{createdAt: time.Now().Add(-time.Hour)}

	envelope, err := Execute(t.Context(), dashboard, request, Dependencies{GitHub: target})
	if err != nil {
		t.Fatalf("Execute(): %v", err)
	}

	if envelope.Outcome != operation.OutcomePolicyRefused || len(target.calls) != 1 || target.calls[0].method != "GET" {
		t.Fatalf("cooldown outcome = %s, calls = %+v", envelope.Outcome, target.calls)
	}
}

func TestExecuteNotifyPostsOnlyAfterAllGuards(t *testing.T) {
	dashboard, request := notifyFixture()
	target := &notificationTarget{createdAt: time.Now().Add(-48 * time.Hour), comments: []map[string]any{}}

	envelope, err := Execute(t.Context(), dashboard, request, Dependencies{GitHub: target})
	if err != nil {
		t.Fatalf("Execute(): %v", err)
	}

	if envelope.Outcome != operation.OutcomeCompleted || len(target.calls) == 0 || target.calls[len(target.calls)-1].method != "POST" {
		t.Fatalf("FYI outcome = %s, calls = %+v", envelope.Outcome, target.calls)
	}

	body, ok := target.posted.(map[string]string)
	if !ok || body["body"] != "FYI @snapcrafters/reviewers" {
		t.Fatalf("unexpected posted FYI: %v", target.posted)
	}
}

func hasWriteCall(calls []targetCall) bool {
	for _, call := range calls {
		if call.method != "GET" {
			return true
		}
	}

	return false
}

func TestNotifyPullRequestMentionsReviewersUnlessAlreadyRequested(t *testing.T) {
	const (
		issue = "repos/snapcrafters/example/issues/7"
		pull  = "repos/snapcrafters/example/pulls/7"
	)

	for _, tc := range []struct {
		name, reviewers string
		wantPost        bool
	}{
		{"other team", `{"teams":[{"slug":"reviewers-other"}]}`, true},
		{"reviewers requested", `{"teams":[{"slug":"reviewers"}]}`, false},
	} {
		t.Run(tc.name, func(t *testing.T) {
			dashboard, request := notifyFixture()
			dashboard.PendingActions[0].Effect.IssueKind = "pull-request"
			target := &fakeGitHub{responses: map[string]string{
				issue:                            `{"created_at":"2023-01-01T00:00:00Z"}`,
				pull:                             `{"state":"open","merged":false}`,
				issue + "/comments?per_page=100": `[]`,
				pull + "/requested_reviewers":    tc.reviewers,
				pull + "/reviews?per_page=100":   `[]`,
				pull + "/comments?per_page=100":  `[]`,
			}}

			_, err := Execute(t.Context(), dashboard, request, Dependencies{GitHub: target})
			if err != nil || (len(target.posts) == 1) != tc.wantPost {
				t.Fatalf("posts = %v, err = %v", target.posts, err)
			}

			if tc.wantPost && target.posts[0].body.(map[string]string)["body"] != "FYI @snapcrafters/reviewers" {
				t.Fatalf("unexpected PR notification: %v", target.posts[0].body)
			}
		})
	}
}

func TestNotifyReentryReadsOnlyMatchingAuthorBodyAndTime(t *testing.T) {
	dashboard, request := notifyFixture()
	request.Run.ID++
	comment := map[string]any{
		"user": map[string]any{"login": "clwsgruk"},
		"body": "FYI @snapcrafters/reviewers", "created_at": dashboard.Operations[1].CreatedAt.Add(-time.Second),
	}
	target := &notificationTarget{comments: []map[string]any{comment}}

	_, err := Execute(t.Context(), dashboard, request, Dependencies{GitHub: target})
	if !errors.Is(err, errUnobservedEffect) || hasWriteCall(target.calls) {
		t.Fatalf("older FYI = %v, calls = %+v", err, target.calls)
	}

	comment["created_at"] = dashboard.Operations[1].CreatedAt.Add(time.Second)
	for _, wrongBody := range []string{"FYI @clwsgruk", "FYI @jnsgruk"} {
		comment["body"] = wrongBody
		if _, err := Execute(t.Context(), dashboard, request, Dependencies{GitHub: target}); !errors.Is(err, errUnobservedEffect) || hasWriteCall(target.calls) {
			t.Fatalf("accepted wrong addressee in %q: %v", wrongBody, err)
		}
	}

	comment["body"] = "FYI @snapcrafters/reviewers"
	comment["user"] = map[string]any{"login": "another-user"}

	if _, err := Execute(t.Context(), dashboard, request, Dependencies{GitHub: target}); !errors.Is(err, errUnobservedEffect) || hasWriteCall(target.calls) {
		t.Fatalf("accepted FYI by a different author: %v", err)
	}

	comment["user"] = map[string]any{"login": "clwsgruk"}
	envelope, err := Execute(t.Context(), dashboard, request, Dependencies{GitHub: target})

	if err != nil || envelope.Outcome != operation.OutcomeAlreadyApplied || envelope.Receipt == nil || hasWriteCall(target.calls) {
		t.Fatalf("observed FYI = %+v, calls = %+v, error = %v", envelope, target.calls, err)
	}
}
