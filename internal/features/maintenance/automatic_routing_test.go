package maintenance

import (
	"testing"
	"time"

	"github.com/dbos-inc/dbos-transact-golang/dbos"
)

func TestAutomaticRecoveryRouting(t *testing.T) {
	for _, tc := range []struct {
		name        string
		observation replayCollection
		wantOutcome string
		wantEffects policyEffects
		priorRerun  bool
		conclusion  string
	}{
		{
			name: "badrequest-bypasses-budget",
			observation: replayCollection{
				Jobs: []replayJob{
					{
						ID:         "2",
						Conclusion: "failure",
						Log:        "snapcraft internal error: BadRequest()",
					},
					{
						ID: "3", Conclusion: "cancelled",
						Annotations: []string{
							`The strategy configuration was canceled because "release.arm64" failed`,
							"Process completed with exit code 1.",
							`"The ubuntu-latest label will migrate to Ubuntu 26 beginning October 19, 2026. For more information, see https://github.com/actions/runner-images/issues/14748"`,
						},
					},
				},
			},

			wantOutcome: "rerun-requested",
			wantEffects: policyEffects{posts: 1},
			priorRerun:  true,
		},
		{
			name: "transport",
			observation: replayCollection{
				Jobs: []replayJob{
					{
						ID:         "2",
						Conclusion: "failure",
						Log:        "Download snap \"go\" (unexpected EOF)",
					},
				},
			},

			wantOutcome: "rerun-requested",
			wantEffects: policyEffects{posts: 1},
		},
		{
			name: "remote-build-request",
			observation: replayCollection{
				Jobs: []replayJob{
					{
						ID:         "2",
						Conclusion: "failure",
						Log:        "Could not find repository at path ~bot/bot-craft-remote-build/+git/snapcraft-example",
					},
				},
			},

			wantOutcome: "rerun-requested",
			wantEffects: policyEffects{posts: 1},
		},
		{
			name: "remote-build-push",
			observation: replayCollection{
				Jobs: []replayJob{{
					ID: "2", Conclusion: "failure",
					Log: "Git operation failed with: Could not push 'HEAD' to '***git.launchpad.net/~bot/bot-craft-remote-build/+git/snapcraft-example-hash' with refspec 'refs/heads/candidate:refs/heads/main' for the git repository in '/home/runner/.cache/snapcraft/remote-build/snapcraft-example-hash/repo'.",
				}},
			},
			wantOutcome: "rerun-requested",
			wantEffects: policyEffects{posts: 1},
		},
		{
			name: "git-fetch-eof",
			observation: replayCollection{
				Jobs: []replayJob{{
					ID: "2", Conclusion: "failure",
					Log: "Cloning into 'snapcraft-example-hash'...\nfatal: early EOF\nfatal: fetch-pack: invalid index-pack output",
				}},
			},
			wantOutcome: "rerun-requested",
			wantEffects: policyEffects{posts: 1},
		},
		{
			name: "platform",
			observation: replayCollection{
				Jobs: []replayJob{
					{
						ID:         "2",
						Conclusion: "cancelled",
						Annotations: []string{
							"The job was not acquired by Runner of type hosted even after multiple attempts",
						},
					},
				},
			},

			wantOutcome: "rerun-requested",
			wantEffects: policyEffects{posts: 1},
		},
		{
			name: "timeout-bypasses-rerun-budget",
			observation: replayCollection{
				Jobs: []replayJob{
					{
						ID:         "2",
						Conclusion: "cancelled",
						Annotations: []string{
							"The job has exceeded the maximum execution time of 6h0m0s",
						},
					},
				},
			},

			wantOutcome: "rerun-requested",
			wantEffects: policyEffects{posts: 1},
			priorRerun:  true,
			conclusion:  "cancelled",
		},
		{
			name: "lxd",
			observation: replayCollection{
				Jobs: []replayJob{
					{
						ID:         "2",
						Conclusion: "failure",
						Log:        "LXD requires additional permissions",
					},
				},
			},

			wantOutcome: "blocked-notification-queued",
			wantEffects: policyEffects{},
		},
		{
			name: "copilot",
			observation: replayCollection{
				Jobs: []replayJob{
					{
						ID:         "2",
						Conclusion: "failure",
						Log:        "The requested model is not supported",
						Name:       "copilot-pull-request-reviewer",
					},
				},
			},

			wantOutcome: "blocked-notification-queued",
			wantEffects: policyEffects{},
		},
	} {
		t.Run(tc.name, func(t *testing.T) {
			env := newPolicyEnvironment(t, policyEnvironmentConfig{writesEnabled: true, conclusion: tc.conclusion})

			input := collectReplayObservation(t, env.store, tc.observation)
			if err := env.store.UpsertFinding(t.Context(), input.Finding); err != nil {
				t.Fatalf("store policy finding: %v", err)
			}

			if tc.priorRerun {
				_, appendAuditErr := env.store.AppendAudit(t.Context(), map[string]any{
					"repo":       input.Finding.Repository,
					"action":     "automatic-rerun",
					"status":     "succeeded",
					"dedupe_key": "automatic-rerun:" + input.Finding.ID,
				})
				if appendAuditErr != nil {
					t.Fatalf("record previous automatic rerun: %v", appendAuditErr)
				}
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
