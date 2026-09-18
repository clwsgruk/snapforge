package maintenance

import (
	"context"
	"encoding/json"
	"errors"
	"fmt"
	"log/slog"
	"slices"
	"strings"
	"sync/atomic"
	"testing"
	"time"

	"github.com/clwsgruk/snapforge/internal/execution"
	"github.com/clwsgruk/snapforge/internal/features/recovery"
	"github.com/clwsgruk/snapforge/internal/harness"
	"github.com/clwsgruk/snapforge/internal/state"
	"github.com/dbos-inc/dbos-transact-golang/dbos"
)

var errAdmissionTransport = errors.New("simulated mutation transport failure")

type admissionGateway struct {
	fakeGateway
	kind      string
	disableAt string
	disable   func()
	reads     atomic.Int32
	posts     atomic.Int32
}

func (g *admissionGateway) Get(_ context.Context, path string, target any) error {
	read := g.reads.Add(1)

	var payload string

	switch path {
	case "repos/example/repo/issues/42":
		payload = `{"created_at":"2020-01-01T00:00:00Z","user":{"login":"other"}}`
	case "repos/example/repo/issues/42/comments?per_page=100":
		payload = `[]`
	case "repos/example/repo/actions/runs/42":
		payload = `{"run_attempt":1,"head_sha":"original","status":"completed","conclusion":"failure"}`
	default:
		return fmt.Errorf("%w: %s", errUnexpectedGitHubRead, path)
	}

	if read == 1 && g.disableAt == "read" {
		g.disable()
	}

	return json.Unmarshal([]byte(payload), target)
}

func (g *admissionGateway) Do(_ context.Context, method, path string, _ any) error {
	expected := "repos/example/repo/issues/42/comments"
	if g.kind == "rerun" {
		expected = "repos/example/repo/actions/runs/42/rerun-failed-jobs"
	}

	if method != "POST" || path != expected {
		return fmt.Errorf("%w: %s %s", errUnexpectedGitHubMutation, method, path)
	}

	post := g.posts.Add(1)
	if post == 1 && g.disableAt == "retry" {
		g.disable()

		return errAdmissionTransport
	}

	return nil
}

func newAdmissionService(t *testing.T, kind, disableAt string) (*Service, *admissionGateway, *state.Store) {
	t.Helper()

	store, err := state.New(t.TempDir())
	if err != nil {
		t.Fatalf("open state: %v", err)
	}

	t.Cleanup(func() {
		if err := store.Close(); err != nil {
			t.Errorf("close state: %v", err)
		}
	})

	logger := slog.New(slog.DiscardHandler)

	engine := newTestEngine(t, execution.Config{
		DatabasePath: store.Path(), ApplicationVersion: "mutation-admission-test", Logger: logger,
	})

	gateway := &admissionGateway{kind: kind, disableAt: disableAt}

	service, err := New(Config{WritesEnabled: disableAt != "entry", NotificationUser: "operator"}, Dependencies{
		Engine: engine, Store: store, Gateway: gateway, Logger: logger,
	})
	if err != nil {
		t.Fatalf("create service: %v", err)
	}

	gateway.disable = service.DisableWrites

	if err := engine.Launch(); err != nil {
		t.Fatalf("launch engine: %v", err)
	}

	return service, gateway, store
}

func admissionInput() findingInput {
	return findingInput{
		Finding: harness.Finding{
			ID: "admission", Repository: "example/repo", Kind: "failed-run",
			Fingerprint: "admission", Status: "open", ObservationRef: "db://documents/1",
		},
		Number: 42, NotificationKind: "issue", RunID: 42, RunAttempt: 1, HeadSHA: "original",
	}
}

func TestMutationAttemptsRenewWriteAdmission(t *testing.T) {
	for _, tc := range []struct {
		name              string
		kind              string
		disableAt         string
		wantReads         int32
		wantPosts         int32
		wantMutated       bool
		wantError         bool
		wantAuditStatuses []string
		wantEvents        int
	}{
		{name: "notification disabled at entry", kind: "notification", disableAt: "entry"},
		{
			name: "notification admitted before read", kind: "notification", disableAt: "read",
			wantReads: 2, wantPosts: 1, wantMutated: true,
			wantAuditStatuses: []string{"succeeded"}, wantEvents: 1,
		},
		{
			name: "notification retry denied", kind: "notification", disableAt: "retry",
			wantReads: 2, wantPosts: 1, wantAuditStatuses: []string{"failed"},
		},
		{name: "rerun disabled at entry", kind: "rerun", disableAt: "entry", wantError: true},
		{
			name: "rerun admitted before read", kind: "rerun", disableAt: "read",
			wantReads: 1, wantPosts: 1, wantMutated: true,
			wantAuditStatuses: []string{"succeeded"}, wantEvents: 1,
		},
		{
			name: "rerun retry denied", kind: "rerun", disableAt: "retry",
			wantReads: 1, wantPosts: 1, wantError: true, wantAuditStatuses: []string{"failed"},
		},
	} {
		t.Run(tc.name, func(t *testing.T) {
			service, gateway, store := newAdmissionService(t, tc.kind, tc.disableAt)
			input := admissionInput()

			if err := store.UpsertFinding(t.Context(), input.Finding); err != nil {
				t.Fatalf("store finding: %v", err)
			}

			var (
				mutated     bool
				workflowErr error
			)

			if tc.kind == "notification" {
				handle, err := dbos.RunWorkflow(service.engine.Context(), service.notifyWorkflow, input, dbos.WithWorkflowID("admission"))
				if err != nil {
					t.Fatalf("run notification: %v", err)
				}

				mutated, workflowErr = handle.GetResult(dbos.WithHandleTimeout(time.Minute))
			} else {
				handle, err := dbos.RunWorkflow(service.engine.Context(), service.rerunWorkflow, input, dbos.WithWorkflowID("admission"))
				if err != nil {
					t.Fatalf("run rerun: %v", err)
				}

				result, err := handle.GetResult(dbos.WithHandleTimeout(time.Minute))
				mutated, workflowErr = result.Requested, err
			}

			if (workflowErr != nil) != tc.wantError {
				t.Errorf("workflow error = %v, want error = %v", workflowErr, tc.wantError)
			}

			// DBOS can persist an unregistered sentinel by message alone.
			if tc.wantError && (workflowErr == nil || !strings.Contains(workflowErr.Error(), errWritesDisabled.Error())) {
				t.Errorf("workflow error = %v, want writes-disabled error", workflowErr)
			}

			if mutated != tc.wantMutated {
				t.Errorf("mutated = %v, want %v", mutated, tc.wantMutated)
			}

			if gateway.reads.Load() != tc.wantReads {
				t.Errorf("GET count = %d, want %d", gateway.reads.Load(), tc.wantReads)
			}

			if gateway.posts.Load() != tc.wantPosts {
				t.Errorf("POST count = %d, want %d", gateway.posts.Load(), tc.wantPosts)
			}

			if service.currentConfig().WritesEnabled {
				t.Error("writes remained enabled")
			}

			audits, err := store.AuditLog(t.Context(), 10)
			if err != nil {
				t.Fatalf("read audits: %v", err)
			}

			statuses := make([]string, 0, len(audits))
			for _, audit := range audits {
				statuses = append(statuses, audit.Status)
			}

			if !slices.Equal(statuses, tc.wantAuditStatuses) {
				t.Errorf("audit statuses = %v, want %v", statuses, tc.wantAuditStatuses)
			}

			events, err := store.ActionEvents(t.Context(), state.ActionEventQuery{Repository: input.Finding.Repository})
			if err != nil {
				t.Fatalf("read action events: %v", err)
			}

			if len(events.Events) != tc.wantEvents {
				t.Errorf("action event count = %d, want %d", len(events.Events), tc.wantEvents)
			}
		})
	}
}

func TestMutationJournalReplayDoesNotRepeatWrites(t *testing.T) {
	for _, kind := range []string{"notification", "rerun"} {
		t.Run(kind, func(t *testing.T) {
			service, gateway, store := newAdmissionService(t, kind, "never")
			input := admissionInput()

			if err := store.UpsertFinding(t.Context(), input.Finding); err != nil {
				t.Fatalf("store finding: %v", err)
			}

			if kind == "notification" {
				handle, err := dbos.RunWorkflow(service.engine.Context(), service.notifyWorkflow, input, dbos.WithWorkflowID("original"))
				if err != nil {
					t.Fatalf("run notification: %v", err)
				}

				written, err := handle.GetResult(dbos.WithHandleTimeout(time.Minute))
				if err != nil || !written {
					t.Fatalf("notification written = %v, error = %v", written, err)
				}

				fork, err := dbos.ForkWorkflow[bool](service.engine.Context(), dbos.ForkWorkflowInput{
					OriginalWorkflowID: "original", ForkedWorkflowID: "replayed", StartStep: 1,
				})
				if err != nil {
					t.Fatalf("fork notification after mutation: %v", err)
				}

				replayed, err := fork.GetResult(dbos.WithHandleTimeout(time.Minute))
				if err != nil || !replayed {
					t.Fatalf("replayed written = %v, error = %v", replayed, err)
				}
			} else {
				handle, err := dbos.RunWorkflow(service.engine.Context(), service.rerunWorkflow, input, dbos.WithWorkflowID("original"))
				if err != nil {
					t.Fatalf("run rerun: %v", err)
				}

				original, err := handle.GetResult(dbos.WithHandleTimeout(time.Minute))
				if err != nil || !original.Requested {
					t.Fatalf("rerun = %+v, error = %v", original, err)
				}

				fork, err := dbos.ForkWorkflow[recovery.RerunResult](service.engine.Context(), dbos.ForkWorkflowInput{
					OriginalWorkflowID: "original", ForkedWorkflowID: "replayed", StartStep: 1,
				})
				if err != nil {
					t.Fatalf("fork rerun after mutation: %v", err)
				}

				replayed, err := fork.GetResult(dbos.WithHandleTimeout(time.Minute))
				if err != nil || replayed != original {
					t.Fatalf("replayed result = %+v, error = %v, want %+v", replayed, err, original)
				}
			}

			if gateway.posts.Load() != 1 {
				t.Errorf("POST count after journal replay = %d, want 1", gateway.posts.Load())
			}

			audits, err := store.AuditLog(t.Context(), 10)
			if err != nil {
				t.Fatalf("read audits: %v", err)
			}

			if len(audits) != 1 || audits[0].Status != "succeeded" {
				t.Errorf("audits after journal replay = %+v, want one success", audits)
			}

			detail, err := service.engine.Detail("replayed")
			if err != nil {
				t.Fatalf("read replayed journal: %v", err)
			}

			if len(detail.Steps) != 2 {
				t.Fatalf("replayed step count = %d, want mutation and event steps", len(detail.Steps))
			}
		})
	}
}
