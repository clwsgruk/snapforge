package maintenance

import (
	"context"
	"io"
	"log/slog"
	"os"
	"path/filepath"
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

func TestRemediationRechecksWritePolicyAfterWaiting(t *testing.T) {
	for _, disableAt := range []string{"before-agent", "after-preflight", "after-validation", "awaiting-approval", "never"} {
		t.Run(disableAt, func(t *testing.T) {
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

			engine, err := execution.New(t.Context(), execution.Config{DatabasePath: store.Path(), ApplicationVersion: "write-policy-test"})
			if err != nil {
				t.Fatalf("create policy test engine: %v", err)
			}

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
					if disableAt == "after-preflight" {
						service.DisableWrites()
					}
				},
				afterValidation: func() {
					if disableAt == "after-validation" {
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
				WritesEnabled: disableAt != "before-agent", NotificationUser: "operator", Artifacts: blobs,
				Remediators: []remediation.Remediator{repair}, Validators: validators, Stager: stager,
			}, Dependencies{Engine: engine, Store: store, Gateway: fakeGateway{}, Logger: slog.New(slog.NewTextHandler(io.Discard, nil))})
			if err != nil {
				t.Fatalf("create policy test service: %v", err)
			}

			launchErr := engine.Launch()
			if launchErr != nil {
				t.Fatalf("launch policy test engine: %v", launchErr)
			}

			t.Cleanup(func() {
				shutdownErr := engine.Shutdown(5 * time.Second)
				if shutdownErr != nil {
					t.Errorf("shutdown policy test engine: %v", shutdownErr)
				}
			})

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

			if disableAt == "awaiting-approval" || disableAt == "never" {
				ctx, cancel := context.WithTimeout(t.Context(), 10*time.Second)
				defer cancel()

				item := waitForTransientReview(ctx, t, store)

				if disableAt == "awaiting-approval" {
					service.DisableWrites()
				}

				decision := harness.Decision{ActionID: item.ID, State: harness.ActionApproved, Nonce: item.Nonce, BindingHash: item.BindingHash, Actor: "operator"}

				_, decideActionItemErr := store.DecideActionItem(ctx, decision)
				if decideActionItemErr != nil {
					t.Fatalf("record policy test approval: %v", decideActionItemErr)
				}

				sendDecisionErr := service.SendDecision(item.ExecutionID, decision)
				if sendDecisionErr != nil {
					t.Fatalf("deliver policy test approval: %v", sendDecisionErr)
				}
			}

			result, err := handle.GetResult()
			if disableAt == "never" {
				if err != nil || result.Outcome != "pull-request-submitted" || stager.submissions.Load() != 1 {
					t.Fatalf("enabled repair=%+v err=%v submissions=%d", result, err, stager.submissions.Load())
				}

				stage, submitted := stager.stageInput.Load(), stager.submitInput.Load()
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

			beforeAgent := disableAt == "before-agent" || disableAt == "after-preflight"
			if (beforeAgent && repair.calls.Load() != 0) ||
				((beforeAgent || disableAt == "after-validation") && stager.stages.Load() != 0) {
				t.Fatalf("disabled operations ran: agents=%d stages=%d", repair.calls.Load(), stager.stages.Load())
			}
		})
	}
}
