package maintenance

import (
	"context"
	"errors"
	"log/slog"
	"path/filepath"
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

var errMissingActionlint = errors.New("required runner tool is missing: actionlint")

func TestFindingPolicyRoutesWithoutUnnecessaryAgents(t *testing.T) {
	serviceJob := replayJob{
		ID:         "1",
		Conclusion: "failure",
		Log:        "snapcraft internal error: ServerError()",
	}

	for _, test := range []struct {
		name        string
		diagnostic  string
		annotation  string
		path        string
		jobName     string
		conclusion  string
		statuses    []string
		validator   string
		review      bool
		confirm     bool
		mixed       bool
		incomplete  bool
		observe     bool
		missingTool bool
		priorRerun  bool

		outcome string
		posts   int32
		checks  int32
		repairs int32
	}{
		{
			name:       "pages-same-job-conflict",
			path:       "dynamic/pages/pages-build-deployment",
			diagnostic: "No server is currently available to service your request\nDeployment failed, try again later.",
			review:     true,
			confirm:    true,
			outcome:    "pages-review-required",
		},
		{
			name:       "snapcraft-same-job-conflict",
			diagnostic: "snapcraft internal error: ServerError()\nsnapcraft internal error: BadRequest()",
			review:     true,
			outcome:    "dismissed",
		},
		{
			name:       "badrequest-bypasses-budget",
			diagnostic: "snapcraft internal error: BadRequest()",
			priorRerun: true,
			outcome:    "rerun-requested",
			posts:      1,
		},
		{
			name:       "transport",
			diagnostic: "Download snap \"go\" (unexpected EOF)",
			outcome:    "rerun-requested",
			posts:      1,
		},
		{
			name:       "remote-build-request",
			diagnostic: "Could not find repository at path ~bot/bot-craft-remote-build/+git/snapcraft-example",
			outcome:    "rerun-requested",
			posts:      1,
		},
		{
			name:       "platform",
			annotation: "The job was not acquired by Runner of type hosted even after multiple attempts",
			outcome:    "rerun-requested",
			posts:      1,
		},
		{
			name:       "timeout-bypasses-rerun-budget",
			annotation: "The job has exceeded the maximum execution time of 6h0m0s",
			conclusion: "cancelled",
			priorRerun: true,
			outcome:    "rerun-requested",
			posts:      1,
		},
		{
			name:       "lxd",
			diagnostic: "LXD requires additional permissions",
			outcome:    "blocked-notification-queued",
		},
		{
			name:       "copilot",
			diagnostic: "The requested model is not supported",
			jobName:    "copilot-pull-request-reviewer",
			outcome:    "blocked-notification-queued",
		},
		{
			name:       "pages-wait",
			path:       "dynamic/pages/pages-build-deployment",
			diagnostic: "Deployment request failed due to in progress deployment. Please cancel other first or wait for it to complete.",
			statuses:   []string{"deployment_in_progress", "succeed"},
			outcome:    "rerun-requested",
			posts:      1,
			checks:     2,
		},
		{
			name:       "pages-succeeded",
			path:       "dynamic/pages/pages-build-deployment",
			diagnostic: "Deployment failed, try again later.",
			statuses:   []string{"succeed"},
			outcome:    "pages-already-resolved",
			checks:     1,
		},
		{
			name:       "pages-ambiguous",
			path:       "dynamic/pages/pages-build-deployment",
			diagnostic: "Deployment failed, try again later.",
			statuses:   []string{"deployment_failed"},
			outcome:    "pages-review-required",
			checks:     1,
		},
		{
			name:       "pages-missing",
			path:       "dynamic/pages/pages-build-deployment",
			diagnostic: "Deployment failed, try again later.",
			outcome:    "pages-review-required",
			checks:     1,
		},
		{
			name:       "pages-busy",
			path:       "dynamic/pages/pages-build-deployment",
			diagnostic: "Deployment failed, try again later.",
			statuses:   []string{"deployment_in_progress"},
			outcome:    "pages-review-required",
			checks:     5,
		},
		{
			name:       "observe",
			diagnostic: "Download snap \"go\" (unexpected EOF)",
			observe:    true,
			outcome:    "recovery-disabled",
		},
		{
			name:       "mixed",
			diagnostic: "source.cpp:1:2: error: broken type",
			mixed:      true,
			review:     true,
			outcome:    "dismissed",
		},
		{
			name:       "incomplete",
			diagnostic: "snapcraft internal error: ServerError()",
			incomplete: true,
			review:     true,
			outcome:    "dismissed",
		},
		{
			name:       "human-cannot-bypass-pages-state",
			path:       "dynamic/pages/pages-build-deployment",
			diagnostic: "Deployment failed, try again later.",
			mixed:      true,
			review:     true,
			confirm:    true,
			outcome:    "pages-review-required",
		},
		{
			name:       "human-cannot-bypass-validator",
			diagnostic: "uses a deprecated version of `actions/upload-artifact: v3`",
			mixed:      true,
			review:     true,
			confirm:    true,
			outcome:    "validation-unavailable",
		},
		{
			name:       "missing-specific-validator",
			diagnostic: "uses a deprecated version of `actions/upload-artifact: v3`",
			outcome:    "validation-unavailable",
		},
		{
			name:        "missing-runner-tool",
			diagnostic:  "uses a deprecated version of `actions/upload-artifact: v3`",
			validator:   "github-workflow",
			missingTool: true,
			outcome:     "validation-unavailable",
		},
		{
			name:       "validated-repair-admitted",
			diagnostic: "uses a deprecated version of `actions/upload-artifact: v3`",
			validator:  "github-workflow",
			outcome:    "remediation-started",
			repairs:    1,
		},
	} {
		t.Run(test.name, func(t *testing.T) {
			root := t.TempDir()

			store, err := state.New(root)
			if err != nil {
				t.Fatalf("open policy state: %v", err)
			}

			t.Cleanup(func() {
				closeErr := store.Close()
				if closeErr != nil {
					t.Errorf("close policy state: %v", closeErr)
				}
			})

			engine, err := execution.New(t.Context(), execution.Config{
				DatabasePath:       filepath.Join(root, "monitor.db"),
				ApplicationVersion: "policy-test",
			})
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
				validator.preflight = errMissingActionlint
			}

			validators, err := validation.New(validator)
			if err != nil {
				t.Fatalf("create policy validators: %v", err)
			}

			gateway := &policyGateway{
				statuses:   test.statuses,
				conclusion: test.conclusion,
			}
			classifier := &unexpectedClassifier{}
			remediator := &policyRemediator{root: root}

			s, err := New(Config{
				WritesEnabled:     !test.observe,
				NotificationUser:  "operator",
				AgentClassifier:   classifier,
				PagesPollInterval: time.Millisecond,
				Remediators:       []remediation.Remediator{remediator},
				Validators:        validators,
				Artifacts:         artifacts,
				Stager:            policyStager{},
			}, Dependencies{
				Engine:  engine,
				Store:   store,
				Gateway: gateway,
				Logger:  slog.New(slog.DiscardHandler),
			})
			if err != nil {
				t.Fatalf("create policy service: %v", err)
			}

			launchErr := engine.Launch()
			if launchErr != nil {
				t.Fatalf("launch policy engine: %v", launchErr)
			}

			t.Cleanup(func() {
				shutdownErr := engine.Shutdown(time.Second)
				if shutdownErr != nil {
					t.Errorf("shutdown policy engine: %v", shutdownErr)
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

			input := collectReplayObservation(t, store, replayCollection{
				Jobs:         jobs,
				WorkflowPath: test.path,
			})

			upsertFindingErr := store.UpsertFinding(t.Context(), input.Finding)
			if upsertFindingErr != nil {
				t.Fatalf("store policy finding: %v", upsertFindingErr)
			}

			if test.priorRerun {
				_, appendAuditErr := store.AppendAudit(t.Context(), map[string]any{
					"repo":       input.Finding.Repository,
					"action":     "automatic-rerun",
					"status":     "succeeded",
					"dedupe_key": "automatic-rerun:" + input.Finding.ID,
				})
				if appendAuditErr != nil {
					t.Fatalf("record previous automatic rerun: %v", appendAuditErr)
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

				decision := harness.Decision{
					ActionID:    item.ID,
					State:       harness.ActionRejected,
					Nonce:       item.Nonce,
					BindingHash: item.BindingHash,
					Actor:       "operator",
				}
				if test.confirm {
					decision.State, decision.Disposition = harness.ActionApproved, harness.NonTransient
				}

				_, decideActionItemErr := store.DecideActionItem(ctx, decision)
				if decideActionItemErr != nil {
					t.Fatalf("record policy review: %v", decideActionItemErr)
				}

				sendDecisionErr := s.SendDecision(item.ExecutionID, decision)
				if sendDecisionErr != nil {
					t.Fatalf("deliver policy review: %v", sendDecisionErr)
				}
			}

			result, err := handle.GetResult()
			if err != nil {
				t.Fatalf("complete finding workflow: %v", err)
			}

			if result.Outcome != test.outcome {
				t.Fatalf("finding outcome = %q, want %q", result.Outcome, test.outcome)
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

				getResultResult, getResultErr := repair.GetResult()
				if getResultErr != nil || getResultResult.Outcome != "no-change-required" {
					t.Fatalf("repair=%+v err=%v", getResultResult, getResultErr)
				}
			}

			repeated, repeatErr := dbos.RunWorkflow(engine.Context(), s.findingWorkflow, input, dbos.WithWorkflowID("policy-finding"))
			if repeatErr != nil {
				t.Fatalf("repeat completed finding: %v", repeatErr)
			}

			getResultRepeatedResult, getResultRepeatErr := repeated.GetResult()
			if getResultRepeatErr != nil || getResultRepeatedResult.Outcome != result.Outcome {
				t.Fatalf("repeated result=%+v err=%v", getResultRepeatedResult, getResultRepeatErr)
			}

			if got := gateway.posts.Load(); got != test.posts {
				t.Errorf("rerun requests = %d, want %d", got, test.posts)
			}

			if got := gateway.checks.Load(); got != test.checks {
				t.Errorf("Pages state checks = %d, want %d", got, test.checks)
			}

			if got := classifier.calls.Load(); got != 0 {
				t.Errorf("classification agent calls = %d, want 0", got)
			}

			if got := remediator.calls.Load(); got != test.repairs {
				t.Errorf("remediation calls = %d, want %d", got, test.repairs)
			}
		})
	}
}
