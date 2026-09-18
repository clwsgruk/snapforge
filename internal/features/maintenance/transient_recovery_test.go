package maintenance

import (
	"context"
	"encoding/json"
	"errors"
	"fmt"
	"log/slog"
	"path/filepath"
	"strings"
	"sync/atomic"
	"testing"
	"time"

	"github.com/clwsgruk/snapforge/internal/execution"
	"github.com/clwsgruk/snapforge/internal/features/triage"
	"github.com/clwsgruk/snapforge/internal/harness"
	"github.com/clwsgruk/snapforge/internal/state"
	"github.com/dbos-inc/dbos-transact-golang/dbos"
)

var (
	errUnexpectedGitHubRead          = errors.New("unexpected GitHub read")
	errUnexpectedGitHubMutation      = errors.New("unexpected GitHub mutation")
	errUnexpectedClassificationAgent = errors.New("classification agent must not run for ServerError")
)

type transientGateway struct {
	fakeGateway
	posts atomic.Int32
}

func (g *transientGateway) Get(_ context.Context, path string, target any) error {
	if path != "repos/snapcrafters/audacity/actions/runs/33958786670" {
		return fmt.Errorf("%w: %s", errUnexpectedGitHubRead, path)
	}

	return json.Unmarshal([]byte(`{"run_attempt":2,"head_sha":"original","status":"completed","conclusion":"failure"}`), target)
}

func (g *transientGateway) Do(_ context.Context, method, path string, _ any) error {
	if method != "POST" || path != "repos/snapcrafters/audacity/actions/runs/33958786670/rerun-failed-jobs" {
		return fmt.Errorf("%w: %s %s", errUnexpectedGitHubMutation, method, path)
	}

	g.posts.Add(1)

	return nil
}

type unexpectedClassifier struct{ calls atomic.Int32 }

func (*unexpectedClassifier) ID() string { return "unexpected-agent" }
func (c *unexpectedClassifier) Classify(context.Context, triage.Input) (triage.Signal, error) {
	c.calls.Add(1)

	return triage.Signal{}, errUnexpectedClassificationAgent
}

func TestServerErrorRecoveryNeverEntersAgentRemediation(t *testing.T) {
	for _, priorRerun := range []bool{false, true} {
		t.Run(fmt.Sprintf("prior-rerun-%t", priorRerun), func(t *testing.T) {
			ctx, cancel := context.WithTimeout(t.Context(), 10*time.Second)
			defer cancel()

			root := t.TempDir()

			store, err := state.New(root)
			if err != nil {
				t.Fatalf("open state: %v", err)
			}

			t.Cleanup(func() {
				closeErr := store.Close()
				if closeErr != nil {
					t.Errorf("close state: %v", closeErr)
				}
			})

			engine := newTestEngine(t, execution.Config{DatabasePath: filepath.Join(root, "monitor.db"), ApplicationVersion: "test"})

			gateway, classifier := &transientGateway{}, &unexpectedClassifier{}

			s, err := New(Config{WritesEnabled: true, NotificationUser: "operator", AgentClassifier: classifier}, Dependencies{
				Engine: engine, Store: store, Gateway: gateway, Logger: slog.New(slog.DiscardHandler),
			})
			if err != nil {
				t.Fatalf("create service: %v", err)
			}

			launchErr := engine.Launch()
			if launchErr != nil {
				t.Fatalf("launch engine: %v", launchErr)
			}

			observation := map[string]any{"failed_runs": []any{map[string]any{
				"id": int64(33958786670), "run_attempt": 2, "head_sha": "original", "workflow_kind": "release", "name": "Release",
				"details": map[string]any{"evidence_complete": true, "job_evidence": []any{map[string]any{
					"id": "101288812850", "name": "Release (arm64)", "conclusion": "failure", "complete": true,
					"lines": []string{"snapcraft internal error: ServerError()", "Process completed with exit code 1."},
				}}},
			}}}

			reference, err := store.CreateDocument(ctx, "observation", "attempt-2", observation)
			if err != nil {
				t.Fatalf("store observation: %v", err)
			}

			findings := extractFindings("snapcrafters/audacity", reference, observation)
			if len(findings) != 1 {
				t.Fatalf("fixture finding count = %d, want 1", len(findings))
			}

			input := findings[0]

			upsertFindingErr := store.UpsertFinding(ctx, input.Finding)
			if upsertFindingErr != nil {
				t.Fatalf("store finding: %v", upsertFindingErr)
			}

			if priorRerun {
				_, appendAuditErr := store.AppendAudit(ctx, map[string]any{"repo": input.Finding.Repository, "action": "automatic-rerun", "status": "succeeded", "dedupe_key": "automatic-rerun:" + input.Finding.ID})
				if appendAuditErr != nil {
					t.Fatalf("record previous automatic rerun: %v", appendAuditErr)
				}
			}

			handle, err := dbos.RunWorkflow(engine.Context(), s.findingWorkflow, input, dbos.WithWorkflowID("server-error-finding"))
			if err != nil {
				t.Fatalf("start finding workflow: %v", err)
			}

			if priorRerun {
				item := waitForTransientReview(ctx, t, store)
				if gateway.posts.Load() != 0 || item.Kind != "classification-review" || !strings.Contains(item.Summary, "still transient") {
					t.Fatalf("posts=%d, action=%+v, want explicit rerun review", gateway.posts.Load(), item)
				}

				decision := harness.Decision{ActionID: item.ID, Nonce: item.Nonce, BindingHash: item.BindingHash, State: harness.ActionApproved, Disposition: harness.Transient, Actor: "operator"}

				_, decideActionItemErr := store.DecideActionItem(ctx, decision)
				if decideActionItemErr != nil {
					t.Fatalf("confirm another transient rerun: %v", decideActionItemErr)
				}

				sendDecisionErr := s.SendDecision(item.ExecutionID, decision)
				if sendDecisionErr != nil {
					t.Fatalf("deliver review decision: %v", sendDecisionErr)
				}
			}

			result, err := handle.GetResult(dbos.WithHandleTimeout(10 * time.Second))
			if err != nil || result.Disposition != "transient" || result.Outcome != "rerun-requested" || gateway.posts.Load() != 1 || classifier.calls.Load() != 0 {
				t.Fatalf("result=%+v, error=%v, posts=%d, agent calls=%d", result, err, gateway.posts.Load(), classifier.calls.Load())
			}

			classifications, err := store.Classifications(ctx, input.Finding.ID, 10)
			if err != nil || len(classifications) == 0 {
				t.Fatalf("classifications=%v, error=%v", classifications, err)
			}

			for _, classification := range classifications {
				if classification.Disposition != harness.Transient || !classification.Authoritative {
					t.Fatalf("classification changed after retry exhaustion: %+v", classification)
				}
			}

			detail, err := engine.Detail("server-error-finding")
			if err != nil {
				t.Fatalf("read workflow: %v", err)
			}

			for _, step := range detail.Steps {
				if strings.Contains(step.Name, "remediat") {
					t.Fatalf("transient workflow entered remediation: %+v", step)
				}
			}
		})
	}
}

func waitForTransientReview(ctx context.Context, t *testing.T, store *state.Store) harness.ActionItem {
	t.Helper()

	ctx, cancel := context.WithTimeout(ctx, 10*time.Second)
	defer cancel()

	ticker := time.NewTicker(10 * time.Millisecond)
	defer ticker.Stop()

	for {
		items, err := store.ActionItems(ctx, harness.ActionPending, 10)
		if err != nil {
			t.Fatalf("read pending review: %v", err)
		}

		if len(items) == 1 {
			return items[0]
		}

		select {
		case <-ctx.Done():
			t.Fatalf("waiting for transient review: %v", ctx.Err())
		case <-ticker.C:
		}
	}
}

func TestAutomaticRerunBudgetExceptions(t *testing.T) {
	for _, test := range []struct {
		recovery string
		want     bool
	}{
		{recovery: "", want: false},
		{recovery: triage.RecoveryGitHubTimeout, want: true},
		{recovery: triage.RecoverySnapcraftBadRequest, want: true},
	} {
		if got := bypassesAutomaticRerunBudget(triage.RecoveryPolicy(test.recovery)); got != test.want {
			t.Errorf("bypassesAutomaticRerunBudget(%q)=%t, want %t", test.recovery, got, test.want)
		}
	}
}
