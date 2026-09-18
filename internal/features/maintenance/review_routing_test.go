package maintenance

import (
	"context"
	"testing"
	"time"

	"github.com/clwsgruk/snapforge/internal/harness"
	"github.com/dbos-inc/dbos-transact-golang/dbos"
)

func TestHumanReviewPreservesRecoveryAndValidationPolicy(t *testing.T) {
	for _, tc := range []struct {
		name              string
		observation       replayCollection
		wantOutcome       string
		wantEffects       policyEffects
		decision          harness.Decision
		wantHumanRevision bool
	}{
		{
			name: "pages-same-job-conflict",
			observation: replayCollection{
				Jobs: []replayJob{
					{
						ID:         "2",
						Conclusion: "failure",
						Log:        "No server is currently available to service your request\nDeployment failed, try again later.",
					},
				},
				WorkflowPath: "dynamic/pages/pages-build-deployment",
			},

			wantOutcome:       "pages-review-required",
			wantEffects:       policyEffects{},
			decision:          harness.Decision{State: harness.ActionApproved, Disposition: harness.NonTransient},
			wantHumanRevision: true,
		},
		{
			name: "snapcraft-same-job-conflict",
			observation: replayCollection{
				Jobs: []replayJob{
					{
						ID:         "2",
						Conclusion: "failure",
						Log:        "snapcraft internal error: ServerError()\nsnapcraft internal error: BadRequest()",
					},
				},
			},

			wantOutcome: "dismissed",
			wantEffects: policyEffects{},
			decision:    harness.Decision{State: harness.ActionRejected},
		},
		{
			name: "mixed",
			observation: replayCollection{
				Jobs: []replayJob{
					{
						ID:         "2",
						Conclusion: "failure",
						Log:        "source.cpp:1:2: error: broken type",
					},
					{
						ID:         "1",
						Conclusion: "failure",
						Log:        "snapcraft internal error: ServerError()",
					},
				},
			},

			wantOutcome: "dismissed",
			wantEffects: policyEffects{},
			decision:    harness.Decision{State: harness.ActionRejected},
		},
		{
			name: "incomplete",
			observation: replayCollection{
				Jobs: []replayJob{
					{
						ID:                     "2",
						Conclusion:             "failure",
						Log:                    "snapcraft internal error: ServerError()",
						AnnotationsUnavailable: true,
					},
				},
			},

			wantOutcome: "dismissed",
			wantEffects: policyEffects{},
			decision:    harness.Decision{State: harness.ActionRejected},
		},
		{
			name: "human-cannot-bypass-pages-state",
			observation: replayCollection{
				Jobs: []replayJob{
					{
						ID:         "2",
						Conclusion: "failure",
						Log:        "Deployment failed, try again later.",
					},
					{
						ID:         "1",
						Conclusion: "failure",
						Log:        "snapcraft internal error: ServerError()",
					},
				},
				WorkflowPath: "dynamic/pages/pages-build-deployment",
			},

			wantOutcome:       "pages-review-required",
			wantEffects:       policyEffects{},
			decision:          harness.Decision{State: harness.ActionApproved, Disposition: harness.NonTransient},
			wantHumanRevision: true,
		},
		{
			name: "human-cannot-bypass-validator",
			observation: replayCollection{
				Jobs: []replayJob{
					{
						ID:         "2",
						Conclusion: "failure",
						Log:        "uses a deprecated version of `actions/upload-artifact: v3`",
					},
					{
						ID:         "1",
						Conclusion: "failure",
						Log:        "snapcraft internal error: ServerError()",
					},
				},
			},

			wantOutcome:       "validation-unavailable",
			wantEffects:       policyEffects{},
			decision:          harness.Decision{State: harness.ActionApproved, Disposition: harness.NonTransient},
			wantHumanRevision: true,
		},
	} {
		t.Run(tc.name, func(t *testing.T) {
			env := newPolicyEnvironment(t, policyEnvironmentConfig{writesEnabled: true})

			input := collectReplayObservation(t, env.store, tc.observation)
			if err := env.store.UpsertFinding(t.Context(), input.Finding); err != nil {
				t.Fatalf("store policy finding: %v", err)
			}

			handle, err := dbos.RunWorkflow(env.engine.Context(), env.service.findingWorkflow, input, dbos.WithWorkflowID("policy-finding"))
			if err != nil {
				t.Fatalf("start policy finding: %v", err)
			}

			ctx, cancel := context.WithTimeout(t.Context(), 5*time.Second)
			defer cancel()

			item := waitForTransientReview(ctx, t, env.store)

			decision := tc.decision
			decision.ActionID, decision.Nonce, decision.BindingHash = item.ID, item.Nonce, item.BindingHash
			decision.Actor = "operator"

			_, decideActionItemErr := env.store.DecideActionItem(ctx, decision)
			if decideActionItemErr != nil {
				t.Fatalf("record policy review: %v", decideActionItemErr)
			}

			sendDecisionErr := env.service.SendDecision(item.ExecutionID, decision)
			if sendDecisionErr != nil {
				t.Fatalf("deliver policy review: %v", sendDecisionErr)
			}

			result, err := handle.GetResult(dbos.WithHandleTimeout(10 * time.Second))
			if err != nil {
				t.Fatalf("complete finding workflow: %v", err)
			}

			if result.Outcome != tc.wantOutcome {
				t.Fatalf("finding outcome = %q, want %q", result.Outcome, tc.wantOutcome)
			}

			if tc.wantHumanRevision {
				classifications, err := env.store.Classifications(t.Context(), input.Finding.ID, 10)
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

			repeated, repeatErr := dbos.RunWorkflow(env.engine.Context(), env.service.findingWorkflow, input, dbos.WithWorkflowID("policy-finding"))
			if repeatErr != nil {
				t.Fatalf("repeat completed finding: %v", repeatErr)
			}

			getResultRepeatedResult, getResultRepeatErr := repeated.GetResult(dbos.WithHandleTimeout(10 * time.Second))
			if getResultRepeatErr != nil || getResultRepeatedResult.Outcome != result.Outcome {
				t.Fatalf("repeated result=%+v err=%v", getResultRepeatedResult, getResultRepeatErr)
			}

			if got := env.gateway.posts.Load(); got != tc.wantEffects.posts {
				t.Errorf("rerun requests = %d, want %d", got, tc.wantEffects.posts)
			}

			if got := env.gateway.checks.Load(); got != tc.wantEffects.checks {
				t.Errorf("Pages state checks = %d, want %d", got, tc.wantEffects.checks)
			}

			if got := env.classifier.calls.Load(); got != 0 {
				t.Errorf("classification agent calls = %d, want 0", got)
			}

			if got := env.remediator.calls.Load(); got != tc.wantEffects.repairs {
				t.Errorf("remediation calls = %d, want %d", got, tc.wantEffects.repairs)
			}
		})
	}
}
