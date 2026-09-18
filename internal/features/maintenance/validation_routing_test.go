package maintenance

import (
	"testing"
	"time"

	"github.com/dbos-inc/dbos-transact-golang/dbos"
)

func TestRemediationAdmissionRequiresValidation(t *testing.T) {
	for _, tc := range []struct {
		name        string
		observation replayCollection
		wantOutcome string
		wantEffects policyEffects
		validator   policyValidator
	}{
		{
			name: "missing-specific-validator",
			observation: replayCollection{
				Jobs: []replayJob{
					{
						ID:         "2",
						Conclusion: "failure",
						Log:        "uses a deprecated version of `actions/upload-artifact: v3`",
					},
				},
			},

			wantOutcome: "validation-unavailable",
			wantEffects: policyEffects{},
			validator:   policyValidator{id: "snapcraft-native-lxd"},
		},
		{
			name: "missing-runner-tool",
			observation: replayCollection{
				Jobs: []replayJob{
					{
						ID:         "2",
						Conclusion: "failure",
						Log:        "uses a deprecated version of `actions/upload-artifact: v3`",
					},
				},
			},

			wantOutcome: "validation-unavailable",
			wantEffects: policyEffects{},
			validator:   policyValidator{id: "github-workflow", preflight: errMissingActionlint},
		},
		{
			name: "validated-repair-admitted",
			observation: replayCollection{
				Jobs: []replayJob{
					{
						ID:         "2",
						Conclusion: "failure",
						Log:        "uses a deprecated version of `actions/upload-artifact: v3`",
					},
				},
			},

			wantOutcome: "remediation-started",
			wantEffects: policyEffects{repairs: 1},
			validator:   policyValidator{id: "github-workflow"},
		},
	} {
		t.Run(tc.name, func(t *testing.T) {
			env := newPolicyEnvironment(t, policyEnvironmentConfig{writesEnabled: true, validator: tc.validator})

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

			if tc.wantEffects.repairs > 0 {
				classifications, err := env.store.Classifications(t.Context(), input.Finding.ID, 10)
				if err != nil || len(classifications) != 1 {
					t.Fatalf("classifications=%v err=%v", classifications, err)
				}

				repair, err := dbos.RetrieveWorkflow[remediationResult](env.engine.Context(), remediationExecutionID(input.Finding.ID, classifications[0].ID))
				if err != nil {
					t.Fatalf("retrieve admitted remediation: %v", err)
				}

				getResultResult, getResultErr := repair.GetResult(dbos.WithHandleTimeout(10 * time.Second))
				if getResultErr != nil || getResultResult.Outcome != "no-change-required" {
					t.Fatalf("repair=%+v err=%v", getResultResult, getResultErr)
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
