package maintenance

import (
	"testing"
	"time"

	"github.com/dbos-inc/dbos-transact-golang/dbos"
)

func TestPagesStateRouting(t *testing.T) {
	for _, tc := range []struct {
		name        string
		observation replayCollection
		wantOutcome string
		wantEffects policyEffects
		statuses    []string
	}{
		{
			name: "pages-wait",
			observation: replayCollection{
				Jobs: []replayJob{
					{
						ID:         "2",
						Conclusion: "failure",
						Log:        "Deployment request failed due to in progress deployment. Please cancel other first or wait for it to complete.",
					},
				},
				WorkflowPath: "dynamic/pages/pages-build-deployment",
			},

			wantOutcome: "rerun-requested",
			wantEffects: policyEffects{posts: 1, checks: 2},
			statuses:    []string{"deployment_in_progress", "succeed"},
		},
		{
			name: "pages-succeeded",
			observation: replayCollection{
				Jobs: []replayJob{
					{
						ID:         "2",
						Conclusion: "failure",
						Log:        "Deployment failed, try again later.",
					},
				},
				WorkflowPath: "dynamic/pages/pages-build-deployment",
			},

			wantOutcome: "pages-already-resolved",
			wantEffects: policyEffects{checks: 1},
			statuses:    []string{"succeed"},
		},
		{
			name: "pages-ambiguous",
			observation: replayCollection{
				Jobs: []replayJob{
					{
						ID:         "2",
						Conclusion: "failure",
						Log:        "Deployment failed, try again later.",
					},
				},
				WorkflowPath: "dynamic/pages/pages-build-deployment",
			},

			wantOutcome: "pages-review-required",
			wantEffects: policyEffects{checks: 1},
			statuses:    []string{"deployment_failed"},
		},
		{
			name: "pages-missing",
			observation: replayCollection{
				Jobs: []replayJob{
					{
						ID:         "2",
						Conclusion: "failure",
						Log:        "Deployment failed, try again later.",
					},
				},
				WorkflowPath: "dynamic/pages/pages-build-deployment",
			},

			wantOutcome: "pages-review-required",
			wantEffects: policyEffects{checks: 1},
		},
		{
			name: "pages-busy",
			observation: replayCollection{
				Jobs: []replayJob{
					{
						ID:         "2",
						Conclusion: "failure",
						Log:        "Deployment failed, try again later.",
					},
				},
				WorkflowPath: "dynamic/pages/pages-build-deployment",
			},

			wantOutcome: "pages-review-required",
			wantEffects: policyEffects{checks: 5},
			statuses:    []string{"deployment_in_progress"},
		},
	} {
		t.Run(tc.name, func(t *testing.T) {
			env := newPolicyEnvironment(t, policyEnvironmentConfig{writesEnabled: true, statuses: tc.statuses})

			input := collectReplayObservation(t, env.store, tc.observation)
			if err := env.store.UpsertFinding(t.Context(), input.Finding); err != nil {
				t.Fatalf("store policy finding: %v", err)
			}

			handle, err := dbos.RunWorkflow(env.engine.Context(), env.service.findingWorkflow, input, dbos.WithWorkflowID("policy-finding"))
			if err != nil {
				t.Fatalf("start policy finding: %v", err)
			}

			result, err := handle.GetResult(dbos.WithHandleTimeout(10 * time.Second))
			if err != nil {
				t.Fatalf("complete finding workflow: %v", err)
			}

			if result.Outcome != tc.wantOutcome {
				t.Fatalf("finding outcome = %q, want %q", result.Outcome, tc.wantOutcome)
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
