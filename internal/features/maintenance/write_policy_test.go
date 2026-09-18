package maintenance

import (
	"context"
	"log/slog"
	"os"
	"path/filepath"
	"slices"
	"strings"
	"sync/atomic"
	"testing"
	"time"

	"github.com/clwsgruk/snapforge/internal/artifact"
	"github.com/clwsgruk/snapforge/internal/execution"
	"github.com/clwsgruk/snapforge/internal/features/remediation"
	"github.com/clwsgruk/snapforge/internal/features/validation"
	"github.com/clwsgruk/snapforge/internal/harness"
	"github.com/clwsgruk/snapforge/internal/state"
	"github.com/dbos-inc/dbos-transact-golang/dbos"
)

type writePolicyRemediator struct {
	directory string
	calls     atomic.Int32
}

func (*writePolicyRemediator) ID() string                     { return "policy-repair" }
func (*writePolicyRemediator) Matches(remediation.Input) bool { return true }
func (r *writePolicyRemediator) Remediate(context.Context, remediation.Input) (remediation.Result, error) {
	r.calls.Add(1)

	return remediation.Result{
		Workspace: r.directory, OutputDirectory: r.directory, Summary: "Test repair",
		PatchPath: filepath.Join(r.directory, "change.patch"), LogPath: filepath.Join(r.directory, "execution.log"),
	}, nil
}

type writePolicyValidator struct{ afterValidation, afterPreflight func() }

func (writePolicyValidator) ID() string { return "policy-validator" }
func (v writePolicyValidator) Preflight(context.Context) error {
	if v.afterPreflight != nil {
		v.afterPreflight()
	}

	return nil
}

func (v writePolicyValidator) Validate(context.Context, validation.Input) (validation.Result, error) {
	if v.afterValidation != nil {
		v.afterValidation()
	}

	return validation.Result{ValidatorID: v.ID(), Status: "passed"}, nil
}

type writePolicyStager struct {
	stages, submissions atomic.Int32
	stageInput          atomic.Pointer[remediation.StageInput]
	submitInput         atomic.Pointer[remediation.SubmitInput]
}

func (*writePolicyStager) CurrentBase(context.Context, string) (string, string, error) {
	return "main", "base", nil
}

func (s *writePolicyStager) Stage(_ context.Context, input remediation.StageInput) (remediation.StageResult, error) {
	s.stageInput.Store(&input)
	s.stages.Add(1)

	return remediation.StageResult{Repository: "operator/example", Branch: "repair", CommitSHA: "staged"}, nil
}

func (s *writePolicyStager) Submit(_ context.Context, input remediation.SubmitInput) (string, error) {
	s.submitInput.Store(&input)
	s.submissions.Add(1)

	return "https://github.com/snapcrafters/example/pull/1", nil
}

type writePolicyPhase int

const (
	writePolicyNever writePolicyPhase = iota
	writePolicyAtEntry
	writePolicyAfterPreflight
	writePolicyAfterValidation
	writePolicyAwaitingApproval
)

func TestRemediationRechecksWritePolicyAfterWaiting(t *testing.T) {
	for _, tc := range []struct {
		name            string
		disableAt       writePolicyPhase
		approval        harness.ActionState
		wantError       bool
		wantOutcome     string
		wantRepairs     int32
		wantStages      int32
		wantSubmissions int32
	}{
		{
			name:      "before-agent",
			disableAt: writePolicyAtEntry,
			wantError: true,
		},
		{
			name:      "after-preflight",
			disableAt: writePolicyAfterPreflight,
			wantError: true,
		},
		{
			name:        "after-validation",
			disableAt:   writePolicyAfterValidation,
			wantError:   true,
			wantRepairs: 1,
		},
		{
			name:        "awaiting-approval",
			disableAt:   writePolicyAwaitingApproval,
			approval:    harness.ActionApproved,
			wantError:   true,
			wantRepairs: 1,
			wantStages:  1,
		},
		{
			name:            "never",
			disableAt:       writePolicyNever,
			approval:        harness.ActionApproved,
			wantOutcome:     "pull-request-submitted",
			wantRepairs:     1,
			wantStages:      1,
			wantSubmissions: 1,
		},
	} {
		t.Run(tc.name, func(t *testing.T) {
			root := t.TempDir()

			store, err := state.New(root)
			if err != nil {
				t.Fatalf("open policy test state: %v", err)
			}

			t.Cleanup(func() {
				closeErr := store.Close()
				if closeErr != nil {
					t.Errorf("close policy test state: %v", closeErr)
				}
			})

			engine := newTestEngine(t, execution.Config{DatabasePath: store.Path(), ApplicationVersion: "write-policy-test"})

			blobs, err := artifact.New(filepath.Join(root, "artifacts"), store, 1<<20)
			if err != nil {
				t.Fatalf("create policy test artifacts: %v", err)
			}

			for _, name := range []string{"change.patch", "execution.log"} {
				writeFileErr := os.WriteFile(filepath.Join(root, name), []byte("fixture"), 0o600)
				if writeFileErr != nil {
					t.Fatalf("write policy test output: %v", writeFileErr)
				}
			}

			var service *Service

			validator := writePolicyValidator{
				afterPreflight: func() {
					if tc.disableAt == writePolicyAfterPreflight {
						service.DisableWrites()
					}
				},
				afterValidation: func() {
					if tc.disableAt == writePolicyAfterValidation {
						service.DisableWrites()
					}
				},
			}

			validators, err := validation.New(validator)
			if err != nil {
				t.Fatalf("create policy test validators: %v", err)
			}

			repair, stager := &writePolicyRemediator{directory: root}, &writePolicyStager{}

			service, err = New(Config{
				WritesEnabled: tc.disableAt != writePolicyAtEntry, NotificationUser: "operator", Artifacts: blobs,
				Remediators: []remediation.Remediator{repair}, Validators: validators, Stager: stager,
			}, Dependencies{Engine: engine, Store: store, Gateway: fakeGateway{}, Logger: slog.New(slog.DiscardHandler)})
			if err != nil {
				t.Fatalf("create policy test service: %v", err)
			}

			launchErr := engine.Launch()
			if launchErr != nil {
				t.Fatalf("launch policy test engine: %v", launchErr)
			}

			finding := harness.Finding{ID: "finding", Repository: "snapcrafters/example", Kind: "failed-run", Fingerprint: "test", Status: "open", Summary: "Test failure", ObservationRef: "db://documents/1"}

			upsertFindingErr := store.UpsertFinding(t.Context(), finding)
			if upsertFindingErr != nil {
				t.Fatalf("store policy test finding: %v", upsertFindingErr)
			}

			input := remediationInput{Finding: finding, Classification: harness.Classification{
				ID: "classification", FindingID: finding.ID, Repository: finding.Repository,
				Disposition: harness.NonTransient, Authoritative: true, Confidence: 1,
			}, Attempt: 1}

			handle, err := dbos.RunWorkflow(engine.Context(), service.remediationWorkflow, input, dbos.WithWorkflowID("test-repair"))
			if err != nil {
				t.Fatalf("start policy test remediation: %v", err)
			}

			if tc.approval != "" {
				ctx, cancel := context.WithTimeout(t.Context(), 10*time.Second)
				defer cancel()

				item := waitForTransientReview(ctx, t, store)

				if tc.disableAt == writePolicyAwaitingApproval {
					service.DisableWrites()
				}

				decision := harness.Decision{ActionID: item.ID, State: tc.approval, Nonce: item.Nonce, BindingHash: item.BindingHash, Actor: "operator"}

				_, decideActionItemErr := store.DecideActionItem(ctx, decision)
				if decideActionItemErr != nil {
					t.Fatalf("record policy test approval: %v", decideActionItemErr)
				}

				sendDecisionErr := service.SendDecision(item.ExecutionID, decision)
				if sendDecisionErr != nil {
					t.Fatalf("deliver policy test approval: %v", sendDecisionErr)
				}
			}

			result, err := handle.GetResult(dbos.WithHandleTimeout(10 * time.Second))

			if repair.calls.Load() != tc.wantRepairs {
				t.Errorf("repair calls = %d, want %d", repair.calls.Load(), tc.wantRepairs)
			}

			if stager.stages.Load() != tc.wantStages {
				t.Errorf("stage calls = %d, want %d", stager.stages.Load(), tc.wantStages)
			}

			if stager.submissions.Load() != tc.wantSubmissions {
				t.Errorf("submission calls = %d, want %d", stager.submissions.Load(), tc.wantSubmissions)
			}

			if !tc.wantError {
				if err != nil || result.Outcome != tc.wantOutcome || stager.submissions.Load() != tc.wantSubmissions {
					t.Fatalf("enabled repair=%+v err=%v submissions=%d", result, err, stager.submissions.Load())
				}

				steps, stepsErr := dbos.GetWorkflowSteps(engine.Context(), "test-repair")
				if stepsErr != nil {
					t.Fatalf("read remediation journal: %v", stepsErr)
				}

				type journalStep struct {
					id            int
					name, childID string
				}

				wantJournal := []journalStep{
					{id: 0, name: "resolve-remediation-base"},
					{id: 1, name: "maintenance.agent-remediation", childID: "agent:test-repair:1"},
					{id: 2, name: "DBOS.getResult", childID: "agent:test-repair:1"},
					{id: 3, name: "persist-agent-artifacts-1"},
					{id: 4, name: "maintenance.snap-validation", childID: "validate:test-repair:1"},
					{id: 5, name: "DBOS.getResult", childID: "validate:test-repair:1"},
					{id: 6, name: "persist-validation-1"},
					{id: 7, name: "stage-remediation-1"},
					{id: 8, name: "queue-remediation-approval-1"},
					{id: 9, name: "DBOS.recv"},
					{id: 11, name: "record-remediation-approval"},
					{id: 12, name: "submit-approved-pull-request"},
					{id: 13, name: "record-submitted-pull-request"},
				}

				var gotJournal []journalStep

				for _, step := range steps {
					// Recv reserves timeout step 10 but only records it if the
					// approval was not already pending when the listener starts.
					if step.StepName == "DBOS.sleep" {
						if step.StepID != 10 || step.ChildWorkflowID != "" {
							t.Errorf("timeout journal step = %+v, want sleep at 10 without child", step)
						}

						continue
					}

					gotJournal = append(gotJournal, journalStep{id: int(step.StepID), name: step.StepName, childID: step.ChildWorkflowID})
				}

				if !slices.Equal(gotJournal, wantJournal) {
					t.Errorf("remediation journal = %+v, want %+v", gotJournal, wantJournal)
				}

				stage, submitted := stager.stageInput.Load(), stager.submitInput.Load()
				if stage == nil || submitted == nil {
					t.Fatal("successful publication omitted staging/submission input")
				}

				if stage.Summary != "fix(example): repair snap build" || submitted.Title != stage.Summary {
					t.Fatalf("published repair lacks consistent Conventional Commit subjects: stage=%+v submit=%+v", stage, submitted)
				}

				if !strings.Contains(submitted.Body, "@operator this validated repair is ready for review.") ||
					!strings.Contains(submitted.Body, "<summary>Snapforge Metadata</summary>") ||
					!strings.Contains(submitted.Body, "/commit/staged)") {
					t.Fatalf("PR description lacks operator mention or validated commit: %s", submitted.Body)
				}

				review, _, _ := strings.Cut(submitted.Body, "<details>")
				if !strings.Contains(review, "Test repair") {
					t.Fatalf("PR description lacks the repair agent summary: %s", submitted.Body)
				}
			} else if err == nil || !strings.Contains(err.Error(), "GitHub writes are disabled") || stager.submissions.Load() != 0 {
				t.Fatalf("disabled repair=%+v err=%v submissions=%d", result, err, stager.submissions.Load())
			}
		})
	}
}
