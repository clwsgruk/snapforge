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

func (f *notificationTarget) Do(_ context.Context, method, path string, _ any) error {
	f.calls = append(f.calls, targetCall{method: method, path: path})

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
}

func hasWriteCall(calls []targetCall) bool {
	for _, call := range calls {
		if call.method != "GET" {
			return true
		}
	}

	return false
}

func TestNotifyReentryReadsOnlyMatchingAuthorBodyAndTime(t *testing.T) {
	dashboard, request := notifyFixture()
	request.Run.ID++
	comment := map[string]any{
		"user": map[string]any{"login": "clwsgruk"},
		"body": "FYI @clwsgruk", "created_at": dashboard.Operations[1].CreatedAt.Add(-time.Second),
	}
	target := &notificationTarget{comments: []map[string]any{comment}}

	_, err := Execute(t.Context(), dashboard, request, Dependencies{GitHub: target})
	if !errors.Is(err, errUnobservedEffect) || hasWriteCall(target.calls) {
		t.Fatalf("older FYI = %v, calls = %+v", err, target.calls)
	}

	comment["created_at"] = dashboard.Operations[1].CreatedAt.Add(time.Second)
	envelope, err := Execute(t.Context(), dashboard, request, Dependencies{GitHub: target})

	if err != nil || envelope.Outcome != operation.OutcomeAlreadyApplied || envelope.Receipt == nil || hasWriteCall(target.calls) {
		t.Fatalf("observed FYI = %+v, calls = %+v, error = %v", envelope, target.calls, err)
	}
}
