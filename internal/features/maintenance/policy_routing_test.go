package maintenance

import (
	"context"
	"encoding/json"
	"errors"
	"fmt"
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

type policyGateway struct {
	fakeGateway
	statuses   []string
	conclusion string
	posts      atomic.Int32
	checks     atomic.Int32
}

func (g *policyGateway) Get(_ context.Context, path string, target any) error {
	if strings.Contains(path, "/pages/deployments/") {
		index := int(g.checks.Add(1)) - 1
		if len(g.statuses) == 0 {
			return errors.New("Pages status unavailable")
		}
		payload, err := json.Marshal(map[string]string{"status": g.statuses[min(index, len(g.statuses)-1)]})
		if err != nil {
			return err
		}
		return json.Unmarshal(payload, target)
	}
	conclusion := g.conclusion
	if conclusion == "" {
		conclusion = "failure"
	}
	payload, err := json.Marshal(map[string]any{"run_attempt": 1, "head_sha": "original", "status": "completed", "conclusion": conclusion})
	if err != nil {
		return err
	}
	return json.Unmarshal(payload, target)
}

func (g *policyGateway) Do(_ context.Context, method, path string, _ any) error {
	if method != "POST" || !strings.HasSuffix(path, "/rerun-failed-jobs") {
		return fmt.Errorf("unexpected mutation %s %s", method, path)
	}
	g.posts.Add(1)
	return nil
}

type policyRemediator struct {
	calls atomic.Int32
	root  string
}

func (*policyRemediator) ID() string                     { return "agent-spy" }
func (*policyRemediator) Matches(remediation.Input) bool { return true }
func (r *policyRemediator) Remediate(context.Context, remediation.Input) (remediation.Result, error) {
	r.calls.Add(1)
	path := filepath.Join(r.root, "agent.log")
	if err := os.WriteFile(path, []byte("No source change required."), 0o640); err != nil {
		return remediation.Result{}, err
	}
	return remediation.Result{LogPath: path, OutputDirectory: r.root}, nil
}

type policyStager struct{}

func (policyStager) CurrentBase(context.Context, string) (string, string, error) {
	return "main", "original", nil
}

func (policyStager) Stage(context.Context, remediation.StageInput) (remediation.StageResult, error) {
	return remediation.StageResult{}, errors.New("unexpected staging")
}

func (policyStager) Submit(context.Context, remediation.SubmitInput) (string, error) {
	return "", errors.New("unexpected PR submission")
}

type policyValidator struct {
	id        string
	preflight error
}

func (v policyValidator) ID() string                      { return v.id }
func (v policyValidator) Preflight(context.Context) error { return v.preflight }
func (v policyValidator) Validate(context.Context, validation.Input) (validation.Result, error) {
	return validation.Result{ValidatorID: v.id, Status: "passed"}, nil
}

func TestFindingPolicyRoutesWithoutUnnecessaryAgents(t *testing.T) {
	serviceJob := replayJob{
		ID:         "1",
		Conclusion: "failure",
		Log:        "snapcraft internal error: ServerError()",
	}
	for _, test := range []struct {
		name, diagnostic, annotation, path, jobName, outcome, validator, conclusion string
		statuses                                                                    []string
		review, confirm, mixed, incomplete, observe, missingTool, priorRerun        bool
		posts, checks, repairs                                                      int32
	}{
		{name: "pages-same-job-conflict", path: "dynamic/pages/pages-build-deployment", diagnostic: "No server is currently available to service your request\nDeployment failed, try again later.", review: true, confirm: true, outcome: "pages-review-required"},
		{name: "snapcraft-same-job-conflict", diagnostic: "snapcraft internal error: ServerError()\nsnapcraft internal error: BadRequest()", review: true, outcome: "dismissed"},
		{name: "badrequest-bypasses-budget", diagnostic: "snapcraft internal error: BadRequest()", priorRerun: true, outcome: "rerun-requested", posts: 1},
		{name: "transport", diagnostic: "Download snap \"go\" (unexpected EOF)", outcome: "rerun-requested", posts: 1},
		{name: "remote-build-request", diagnostic: "Could not find repository at path ~bot/bot-craft-remote-build/+git/snapcraft-example", outcome: "rerun-requested", posts: 1},
		{name: "platform", annotation: "The job was not acquired by Runner of type hosted even after multiple attempts", outcome: "rerun-requested", posts: 1},
		{name: "timeout-bypasses-rerun-budget", annotation: "The job has exceeded the maximum execution time of 6h0m0s", conclusion: "cancelled", priorRerun: true, outcome: "rerun-requested", posts: 1},
		{name: "lxd", diagnostic: "LXD requires additional permissions", outcome: "blocked-notification-queued"},
		{name: "copilot", diagnostic: "The requested model is not supported", jobName: "copilot-pull-request-reviewer", outcome: "blocked-notification-queued"},
		{name: "pages-wait", path: "dynamic/pages/pages-build-deployment", diagnostic: "Deployment request failed due to in progress deployment. Please cancel other first or wait for it to complete.", statuses: []string{"deployment_in_progress", "succeed"}, outcome: "rerun-requested", posts: 1, checks: 2},
		{name: "pages-succeeded", path: "dynamic/pages/pages-build-deployment", diagnostic: "Deployment failed, try again later.", statuses: []string{"succeed"}, outcome: "pages-already-resolved", checks: 1},
		{name: "pages-ambiguous", path: "dynamic/pages/pages-build-deployment", diagnostic: "Deployment failed, try again later.", statuses: []string{"deployment_failed"}, outcome: "pages-review-required", checks: 1},
		{name: "pages-missing", path: "dynamic/pages/pages-build-deployment", diagnostic: "Deployment failed, try again later.", outcome: "pages-review-required", checks: 1},
		{name: "pages-busy", path: "dynamic/pages/pages-build-deployment", diagnostic: "Deployment failed, try again later.", statuses: []string{"deployment_in_progress"}, outcome: "pages-review-required", checks: 5},
		{name: "observe", diagnostic: "Download snap \"go\" (unexpected EOF)", observe: true, outcome: "recovery-disabled"},
		{name: "mixed", diagnostic: "source.cpp:1:2: error: broken type", mixed: true, review: true, outcome: "dismissed"},
		{name: "incomplete", diagnostic: "snapcraft internal error: ServerError()", incomplete: true, review: true, outcome: "dismissed"},
		{name: "human-cannot-bypass-pages-state", path: "dynamic/pages/pages-build-deployment", diagnostic: "Deployment failed, try again later.", mixed: true, review: true, confirm: true, outcome: "pages-review-required"},
		{name: "human-cannot-bypass-validator", diagnostic: "uses a deprecated version of `actions/upload-artifact: v3`", mixed: true, review: true, confirm: true, outcome: "validation-unavailable"},
		{name: "missing-specific-validator", diagnostic: "uses a deprecated version of `actions/upload-artifact: v3`", outcome: "validation-unavailable"},
		{name: "missing-runner-tool", diagnostic: "uses a deprecated version of `actions/upload-artifact: v3`", validator: "github-workflow", missingTool: true, outcome: "validation-unavailable"},
		{name: "validated-repair-admitted", diagnostic: "uses a deprecated version of `actions/upload-artifact: v3`", validator: "github-workflow", outcome: "remediation-started", repairs: 1},
	} {
		t.Run(test.name, func(t *testing.T) {
			root := t.TempDir()
			store, err := state.New(root)
			if err != nil {
				t.Fatalf("open policy state: %v", err)
			}
			t.Cleanup(func() {
				if err := store.Close(); err != nil {
					t.Errorf("close policy state: %v", err)
				}
			})
			engine, err := execution.New(t.Context(), execution.Config{DatabasePath: filepath.Join(root, "monitor.db"), ApplicationVersion: "policy-test"})
			if err != nil {
				t.Fatalf("create policy engine: %v", err)
			}
			artifacts, err := artifact.New(filepath.Join(root, "artifacts"), store, 1<<20)
			if err != nil {
				t.Fatalf("create policy artifacts: %v", err)
			}
			validator := policyValidator{id: "snapcraft-native-lxd"}
			if test.validator != "" {
				validator.id = test.validator
			}
			if test.missingTool {
				validator.preflight = errors.New("required runner tool is missing: actionlint")
			}
			validators, err := validation.New(validator)
			if err != nil {
				t.Fatalf("create policy validators: %v", err)
			}
			gateway, classifier, remediator := &policyGateway{statuses: test.statuses, conclusion: test.conclusion}, &unexpectedClassifier{}, &policyRemediator{root: root}
			s, err := New(Config{
				WritesEnabled: !test.observe, NotificationUser: "operator", AgentClassifier: classifier, PagesPollInterval: time.Millisecond,
				Remediators: []remediation.Remediator{remediator}, Validators: validators, Artifacts: artifacts, Stager: policyStager{},
			}, Dependencies{Engine: engine, Store: store, Gateway: gateway, Logger: slog.New(slog.NewTextHandler(io.Discard, nil))})
			if err != nil {
				t.Fatalf("create policy service: %v", err)
			}
			if err := engine.Launch(); err != nil {
				t.Fatalf("launch policy engine: %v", err)
			}
			t.Cleanup(func() {
				if err := engine.Shutdown(time.Second); err != nil {
					t.Errorf("shutdown policy engine: %v", err)
				}
			})
			job := replayJob{
				ID:                     "2",
				Name:                   test.jobName,
				Conclusion:             "failure",
				AnnotationsUnavailable: test.incomplete,
				Log:                    test.diagnostic,
			}
			if test.annotation != "" {
				job.Annotations = []string{test.annotation}
				job.Conclusion = "cancelled"
			}
			jobs := []replayJob{job}
			if test.mixed {
				jobs = append(jobs, serviceJob)
			}
			input := collectReplayObservation(t, store, replayCollection{Jobs: jobs, WorkflowPath: test.path})
			if err := store.UpsertFinding(t.Context(), input.Finding); err != nil {
				t.Fatalf("store policy finding: %v", err)
			}
			if test.priorRerun {
				if _, err := store.AppendAudit(t.Context(), map[string]any{
					"repo": input.Finding.Repository, "action": "automatic-rerun", "status": "succeeded",
					"dedupe_key": "automatic-rerun:" + input.Finding.ID,
				}); err != nil {
					t.Fatalf("record previous automatic rerun: %v", err)
				}
			}
			handle, err := dbos.RunWorkflow(engine.Context(), s.findingWorkflow, input, dbos.WithWorkflowID("policy-finding"))
			if err != nil {
				t.Fatalf("start policy finding: %v", err)
			}
			if test.review {
				ctx, cancel := context.WithTimeout(t.Context(), 5*time.Second)
				defer cancel()
				item := waitForTransientReview(ctx, t, store)
				decision := harness.Decision{ActionID: item.ID, State: harness.ActionRejected, Nonce: item.Nonce, BindingHash: item.BindingHash, Actor: "operator"}
				if test.confirm {
					decision.State, decision.Disposition = harness.ActionApproved, harness.NonTransient
				}
				if _, err := store.DecideActionItem(ctx, decision); err != nil {
					t.Fatalf("record policy review: %v", err)
				}
				if err := s.SendDecision(item.ExecutionID, decision); err != nil {
					t.Fatalf("deliver policy review: %v", err)
				}
			}
			result, err := handle.GetResult()
			if err != nil || result.Outcome != test.outcome {
				t.Fatalf("result=%+v err=%v", result, err)
			}
			if test.confirm {
				classifications, err := store.Classifications(t.Context(), input.Finding.ID, 10)
				if err != nil {
					t.Fatalf("read human-reviewed classifications: %v", err)
				}
				original, human := false, false
				for _, classification := range classifications {
					if classification.ClassifierID == "human:operator" {
						human = classification.Authoritative && classification.Confidence == 1 && classification.Disposition == harness.NonTransient
					}
					if classification.ClassifierID == "mixed-job-evidence" {
						original = !classification.Authoritative && classification.Disposition == harness.Unknown
					}
				}
				if !original || !human {
					t.Fatalf("human decision did not preserve original and add authoritative revision: %+v", classifications)
				}
			}
			if test.repairs > 0 {
				classifications, err := store.Classifications(t.Context(), input.Finding.ID, 10)
				if err != nil || len(classifications) != 1 {
					t.Fatalf("classifications=%v err=%v", classifications, err)
				}
				repair, err := dbos.RetrieveWorkflow[remediationResult](engine.Context(), remediationExecutionID(input.Finding.ID, classifications[0].ID))
				if err != nil {
					t.Fatalf("retrieve admitted remediation: %v", err)
				}
				if result, err := repair.GetResult(); err != nil || result.Outcome != "no-change-required" {
					t.Fatalf("repair=%+v err=%v", result, err)
				}
			}
			repeated, repeatErr := dbos.RunWorkflow(engine.Context(), s.findingWorkflow, input, dbos.WithWorkflowID("policy-finding"))
			if repeatErr != nil {
				t.Fatalf("repeat completed finding: %v", repeatErr)
			}
			if repeatedResult, repeatErr := repeated.GetResult(); repeatErr != nil || repeatedResult.Outcome != result.Outcome {
				t.Fatalf("repeated result=%+v err=%v", repeatedResult, repeatErr)
			}
			if gateway.posts.Load() != test.posts || gateway.checks.Load() != test.checks || classifier.calls.Load() != 0 || remediator.calls.Load() != test.repairs {
				t.Fatalf("posts=%d checks=%d classification-agent=%d remediation-agent=%d", gateway.posts.Load(), gateway.checks.Load(), classifier.calls.Load(), remediator.calls.Load())
			}
		})
	}
}
