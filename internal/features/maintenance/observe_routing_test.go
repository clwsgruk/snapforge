package maintenance

import (
	"testing"
	"time"

	"github.com/dbos-inc/dbos-transact-golang/dbos"
)

func TestObserveModeDisablesRecovery(t *testing.T) {
	for _, tc := range []struct {
		name        string
		observation replayCollection
		wantOutcome string
		wantEffects policyEffects
	}{
		{
			name: "observe",
			observation: replayCollection{
				Jobs: []replayJob{
					{
						ID:         "2",
						Conclusion: "failure",
						Log:        "Download snap \"go\" (unexpected EOF)",
					},
				},
			},

			wantOutcome: "recovery-disabled",
			wantEffects: policyEffects{},
		},
	} {
		t.Run(tc.name, func(t *testing.T) {
			env := newPolicyEnvironment(t, policyEnvironmentConfig{writesEnabled: false})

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
