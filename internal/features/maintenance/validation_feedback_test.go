package maintenance

import (
	"context"
	"errors"
	"fmt"
	"log/slog"
	"os"
	"path/filepath"
	"strings"
	"sync"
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

var errWorkerPermissionDenied = errors.New("worker permission denied")

type feedbackRemediator struct {
	root   string
	mu     sync.Mutex
	inputs []remediation.Input
}

func (*feedbackRemediator) ID() string                     { return "feedback-repair" }
func (*feedbackRemediator) Matches(remediation.Input) bool { return true }
func (r *feedbackRemediator) Remediate(_ context.Context, input remediation.Input) (remediation.Result, error) {
	r.mu.Lock()
	r.inputs = append(r.inputs, input)
	r.mu.Unlock()
	directory := filepath.Join(r.root, input.ExecutionID)

	mkdirAllErr := os.MkdirAll(directory, 0o770)
	if mkdirAllErr != nil {
		return remediation.Result{}, mkdirAllErr
	}

	for name, contents := range map[string]string{"change.patch": "original repair patch", "execution.log": "agent log"} {
		writeFileErr := os.WriteFile(filepath.Join(directory, name), []byte(contents), 0o640)
		if writeFileErr != nil {
			return remediation.Result{}, writeFileErr
		}
	}

	return remediation.Result{Workspace: directory, OutputDirectory: directory, PatchPath: filepath.Join(directory, "change.patch"), LogPath: filepath.Join(directory, "execution.log"), Summary: "Repair"}, nil
}

type feedbackValidator struct {
	calls       atomic.Int32
	recover     bool
	workerError bool
}

func (*feedbackValidator) ID() string { return "feedback-validator" }
func (v *feedbackValidator) Validate(_ context.Context, input validation.Input) (validation.Result, error) {
	call := v.calls.Add(1)

	result := validation.Result{ValidatorID: v.ID(), Status: "failed"}
	if v.workerError {
		return result, errWorkerPermissionDenied
	}

	if v.recover && call > 1 {
		result.Status = "passed"

		return result, nil
	}

	path := filepath.Join(input.OutputDir, "actionlint.log")

	writeFileErr := os.WriteFile(path, []byte("release-content-to-candidate.yml:8: paths filter is not available for workflow_run"), 0o640)
	if writeFileErr != nil {
		return result, writeFileErr
	}

	result.Commands = []validation.CommandResult{{Name: "actionlint", ExitCode: 1, LogPath: path}}

	return result, &validation.Failure{Reason: "actionlint exited with status 1"}
}

func TestRemediationValidationFeedback(t *testing.T) {
	for _, name := range []string{"recovers", "exhausted", "worker-error"} {
		t.Run(name, func(t *testing.T) {
			root := t.TempDir()

			store, err := state.New(root)
			if err != nil {
				t.Fatalf("open feedback test state: %v", err)
			}

			t.Cleanup(func() {
				closeErr := store.Close()
				if closeErr != nil {
					t.Errorf("close feedback test resource: %v", closeErr)
				}
			})

			engine, err := execution.New(t.Context(), execution.Config{DatabasePath: store.Path(), ApplicationVersion: "feedback-test"})
			if err != nil {
				t.Fatalf("create feedback execution engine: %v", err)
			}

			blobs, err := artifact.New(filepath.Join(root, "artifacts"), store, 1<<20)
			if err != nil {
				t.Fatalf("create feedback artifact store: %v", err)
			}

			repair := &feedbackRemediator{root: root}
			validator := &feedbackValidator{recover: name == "recovers", workerError: name == "worker-error"}

			validators, err := validation.New(validator)
			if err != nil {
				t.Fatalf("register feedback validator: %v", err)
			}

			stager := &writePolicyStager{}

			service, err := New(Config{WritesEnabled: true, NotificationUser: "operator", Artifacts: blobs, Remediators: []remediation.Remediator{repair}, Validators: validators, Stager: stager}, Dependencies{Engine: engine, Store: store, Gateway: fakeGateway{}, Logger: slog.New(slog.DiscardHandler)})
			if err != nil {
				t.Fatalf("create feedback maintenance service: %v", err)
			}

			launchErr := engine.Launch()
			if launchErr != nil {
				t.Fatalf("launch feedback execution engine: %v", launchErr)
			}

			t.Cleanup(func() {
				shutdownErr := engine.Shutdown(5 * time.Second)
				if shutdownErr != nil {
					t.Errorf("close feedback test resource: %v", shutdownErr)
				}
			})

			finding := harness.Finding{ID: "finding", Repository: "snapcrafters/example", Kind: "failed-run", Fingerprint: "test", Status: "open", Summary: "Build failed", ObservationRef: "db://documents/1"}

			upsertFindingErr := store.UpsertFinding(t.Context(), finding)
			if upsertFindingErr != nil {
				t.Fatalf("store feedback finding: %v", upsertFindingErr)
			}

			input := remediationInput{Finding: finding, Classification: harness.Classification{ID: "classification", FindingID: finding.ID, Repository: finding.Repository, Disposition: harness.NonTransient, Authoritative: true, Confidence: 1}, Attempt: 1}

			handle, err := dbos.RunWorkflow(engine.Context(), service.remediationWorkflow, input, dbos.WithWorkflowID("feedback-parent"))
			if err != nil {
				t.Fatalf("start feedback remediation: %v", err)
			}

			if name == "recovers" {
				ctx, cancel := context.WithTimeout(t.Context(), 10*time.Second)
				defer cancel()

				item := waitForTransientReview(ctx, t, store)
				decision := harness.Decision{ActionID: item.ID, State: harness.ActionRejected, Nonce: item.Nonce, BindingHash: item.BindingHash, Actor: "operator"}

				_, decideActionItemErr := store.DecideActionItem(ctx, decision)
				if decideActionItemErr != nil {
					t.Fatalf("record proposal rejection: %v", decideActionItemErr)
				}

				sendDecisionErr := service.SendDecision(item.ExecutionID, decision)
				if sendDecisionErr != nil {
					t.Fatalf("deliver proposal rejection: %v", sendDecisionErr)
				}
			}

			result, err := handle.GetResult()

			repair.mu.Lock()
			inputs := append([]remediation.Input(nil), repair.inputs...)
			repair.mu.Unlock()

			wantCalls, wantStages, wantOutcome := 3, int32(0), "validation-failed"
			if name == "recovers" {
				wantCalls, wantStages, wantOutcome = 2, 1, "rejected"
			}

			if name == "worker-error" {
				if err == nil || !strings.Contains(err.Error(), "worker permission denied") || len(inputs) != 1 || stager.stages.Load() != 0 {
					t.Fatalf("result=%+v err=%v inputs=%d stages=%d", result, err, len(inputs), stager.stages.Load())
				}

				return
			}

			if err != nil || result.Outcome != wantOutcome || len(inputs) != wantCalls || stager.stages.Load() != wantStages || stager.submissions.Load() != 0 {
				t.Fatalf("result=%+v err=%v inputs=%d stages=%d", result, err, len(inputs), stager.stages.Load())
			}

			for _, input := range inputs[1:] {
				for _, text := range []string{"original repair patch", "paths filter is not available for workflow_run", "actionlint exited with status 1", "Do not remove or weaken validation checks"} {
					if !strings.Contains(input.Guidance, text) {
						t.Errorf("feedback omitted %q: %s", text, input.Guidance)
					}
				}
			}

			details, err := engine.Detail("feedback-parent")
			if err != nil {
				t.Fatalf("read remediation execution detail: %v", err)
			}

			found := false

			for _, step := range details.Steps {
				if step.Name == fmt.Sprintf("persist-validation-%d", wantCalls) {
					found = true
				}
			}

			if !found {
				t.Fatal("final validation evidence was not persisted")
			}
		})
	}
}
