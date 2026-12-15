package action

import (
	"context"
	"encoding/json"
	"errors"
	"io"
	"slices"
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
	state     string
	pull      string
	reviewers string
	postErr   error
}

func (f *notificationTarget) Get(_ context.Context, path string, target any) error {
	f.calls = append(f.calls, targetCall{method: "GET", path: path})

	var value any

	switch path {
	case "repos/snapcrafters/example/pulls/7":
		return json.Unmarshal([]byte(f.pull), target)
	case "repos/snapcrafters/example/pulls/7/requested_reviewers":
		return json.Unmarshal([]byte(f.reviewers), target)
	case "repos/snapcrafters/example/pulls/7/reviews?per_page=100", "repos/snapcrafters/example/pulls/7/comments?per_page=100":
		return json.Unmarshal([]byte("[]"), target)
	case "repos/snapcrafters/example/issues/7/comments?per_page=100":
		value = f.comments
	case "repos/snapcrafters/example/issues/7":
		value = map[string]any{
			"created_at": f.createdAt, "state": f.state, "user": map[string]any{"login": "another-user"},
			"body": "Testing issue", "assignees": []any{},
		}
	default:
		return io.ErrUnexpectedEOF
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

	return f.postErr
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
				state: "open", createdAt: request.OccurredAt.Add(-48 * time.Hour),
				comments: []map[string]any{{"user": map[string]any{"login": login}, "body": "Already investigating."}},
			}

			event, err := executeFixture(t, dashboard, request, target)
			if err != nil || event.Outcome != operation.OutcomePolicyRefused || hasWriteCall(target.calls) {
				t.Fatalf("existing reply outcome %s, calls %+v, err %v", event.Outcome, target.calls, err)
			}
		})
	}
}

func TestExecuteNotifyHonoursIssueCreationCooldown(t *testing.T) {
	dashboard, request := notifyFixture()
	target := &notificationTarget{createdAt: request.OccurredAt.Add(-time.Hour)}

	envelope, err := executeFixture(t, dashboard, request, target)
	if err != nil {
		t.Fatalf("ExecuteClaim(): %v", err)
	}

	if envelope.Outcome != operation.OutcomePolicyRefused || len(target.calls) != 1 || target.calls[0].method != "GET" {
		t.Fatalf("cooldown outcome = %s, calls = %+v", envelope.Outcome, target.calls)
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

func TestNotifyChecksLiveStateBeforePosting(t *testing.T) {
	const (
		openPull = `{"state":"open","merged":false}`
		other    = `{"teams":[{"slug":"reviewers-other"}]}`
	)
	for _, tc := range []struct {
		name, kind, state, pull, reviewers string
		want                               operation.Outcome
	}{
		{"open issue", "issue", "open", "", "", operation.OutcomeCompleted},
		{"closed issue", "issue", "closed", "", "", operation.OutcomePolicyRefused},
		{"missing state", "issue", "", "", "", operation.OutcomePolicyRefused},
		{"other team", "pull-request", "open", openPull, other, operation.OutcomeCompleted},
		{"reviewers requested", "pull-request", "open", openPull, `{"teams":[{"slug":"reviewers"}]}`, operation.OutcomePolicyRefused},
		{"merged", "pull-request", "open", `{"state":"open","merged":true}`, other, operation.OutcomePolicyRefused},
		{"closed pull", "pull-request", "open", `{"state":"closed","merged":false}`, other, operation.OutcomePolicyRefused},
		{"unknown merge status", "pull-request", "open", `{"state":"open"}`, other, operation.OutcomePolicyRefused},
	} {
		t.Run(tc.name, func(t *testing.T) {
			dashboard, request := notifyFixture()
			dashboard.PendingActions[0].Effect.IssueKind = tc.kind
			target := &notificationTarget{createdAt: request.OccurredAt.Add(-operation.FYICooldown), state: tc.state, pull: tc.pull, reviewers: tc.reviewers}

			event, err := executeFixture(t, dashboard, request, target)
			if err != nil || event.Outcome != tc.want {
				t.Fatalf("outcome = %s, calls = %v, err = %v", event.Outcome, target.calls, err)
			}

			if tc.want == operation.OutcomePolicyRefused {
				if hasWriteCall(target.calls) {
					t.Fatalf("unexpected write: %v", target.calls)
				}

				return
			}

			last := len(target.calls) - 1

			want := targetCall{method: "POST", path: "repos/snapcrafters/example/issues/7/comments"}
			if last < 1 || hasWriteCall(target.calls[:last]) || target.calls[last] != want || target.posted.(map[string]string)["body"] != "FYI @snapcrafters/reviewers" {
				t.Fatalf("calls = %v, body = %v", target.calls, target.posted)
			}
		})
	}
}

func TestNotifyFailsOnMissingPageOrWriteError(t *testing.T) {
	dashboard, request := notifyFixture()
	target := &notificationTarget{state: "open", createdAt: request.OccurredAt.Add(-48 * time.Hour), comments: make([]map[string]any, 100)}
	_, err := executeFixture(t, dashboard, request, target)

	page := targetCall{method: "GET", path: "repos/snapcrafters/example/issues/7/comments?per_page=100&page=2"}
	if !errors.Is(err, io.ErrUnexpectedEOF) || !slices.Contains(target.calls, page) || hasWriteCall(target.calls) {
		t.Fatalf("incomplete participation scan: %v, %v", target.calls, err)
	}

	target.comments = nil

	target.postErr = io.ErrClosedPipe
	if _, err := executeFixture(t, dashboard, request, target); !errors.Is(err, target.postErr) {
		t.Fatalf("post error = %v", err)
	}
}

func TestNotifyReentryReadsOnlyMatchingAuthorBodyAndTime(t *testing.T) {
	dashboard, request := notifyFixture()
	request.Run.Attempt++
	comment := map[string]any{
		"user": map[string]any{"login": "clwsgruk"},
		"body": "FYI @snapcrafters/reviewers", "created_at": dashboard.Operations[1].CreatedAt.Add(-time.Second),
	}
	target := &notificationTarget{comments: []map[string]any{comment}}

	_, err := executeFixture(t, dashboard, request, target)
	if !errors.Is(err, errUnobservedEffect) || hasWriteCall(target.calls) {
		t.Fatalf("older FYI = %v, calls = %+v", err, target.calls)
	}

	comment["created_at"] = dashboard.Operations[1].CreatedAt.Add(time.Second)
	for _, wrongBody := range []string{"FYI @clwsgruk", "FYI @jnsgruk"} {
		comment["body"] = wrongBody
		if _, err := executeFixture(t, dashboard, request, target); !errors.Is(err, errUnobservedEffect) || hasWriteCall(target.calls) {
			t.Fatalf("accepted wrong addressee in %q: %v", wrongBody, err)
		}
	}

	comment["body"] = "FYI @snapcrafters/reviewers"
	comment["user"] = map[string]any{"login": "another-user"}

	if _, err := executeFixture(t, dashboard, request, target); !errors.Is(err, errUnobservedEffect) || hasWriteCall(target.calls) {
		t.Fatalf("accepted FYI by a different author: %v", err)
	}

	comment["user"] = map[string]any{"login": "clwsgruk"}
	envelope, err := executeFixture(t, dashboard, request, target)

	if err != nil || envelope.Outcome != operation.OutcomeAlreadyApplied || envelope.Receipt == nil || hasWriteCall(target.calls) {
		t.Fatalf("observed FYI = %+v, calls = %+v, error = %v", envelope, target.calls, err)
	}
}
