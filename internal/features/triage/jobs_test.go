package triage

import (
	"context"
	"encoding/json"
	"errors"
	"slices"
	"testing"

	"github.com/clwsgruk/snapforge/internal/harness"
)

var errProviderUnavailable = errors.New("provider unavailable")

func TestCancelledJobsRetainIndependentAnnotations(t *testing.T) {
	dependent := `The strategy configuration was canceled because "release.armhf" failed`

	for _, tc := range []struct {
		name        string
		annotations []string
		complete    bool
		id          string
		excluded    bool
	}{
		{
			name:        "dependent",
			annotations: []string{dependent, "The operation was canceled."},
			complete:    true,
			id:          "2",
			excluded:    true,
		},
		{
			name:        "timeout",
			annotations: []string{dependent, "The job has exceeded the maximum execution time of 6h0m0s"},
			complete:    true,
			id:          "2",
		},
		{
			name:        "platform",
			annotations: []string{dependent, "GitHub Actions has encountered an internal error when running your job."},
			complete:    true,
			id:          "2",
		},
		{
			name:        "unknown",
			annotations: []string{dependent, "An independent failure occurred"},
			complete:    true,
			id:          "2",
		},
		{
			name:        "truncated",
			annotations: []string{dependent},
			id:          "2",
		},
		{
			name:        "missing-id",
			annotations: []string{dependent},
			complete:    true,
		},
	} {
		t.Run(tc.name, func(t *testing.T) {
			for _, reverse := range []bool{false, true} {
				annotations := slices.Clone(tc.annotations)
				if reverse {
					slices.Reverse(annotations)
				}

				jobs := []JobEvidence{
					{
						ID:         "1",
						Conclusion: "failure",
						Complete:   true,
						Lines:      []string{"snapcraft internal error: ServerError()"},
					},
					{
						ID:          tc.id,
						Conclusion:  "cancelled",
						Complete:    tc.complete,
						Annotations: annotations,
					},
				}
				agent := classifierFunc(func(context.Context, Input) (Signal, error) {
					t.Fatal("cancellation invoked agent")

					return Signal{}, nil
				})
				input := Input{Finding: harness.Finding{Repository: "example/repo"}}

				result, results, err := New(Registry(), agent).ClassifyJobs(t.Context(), input, jobs, true)
				if err != nil {
					t.Fatalf("classify cancelled job: %v", err)
				}

				if len(results) != 2 {
					t.Fatalf("audit job count = %d, want 2", len(results))
				}

				excluded := results[1].ExcludedReason != ""
				if excluded != tc.excluded {
					t.Errorf("cancelled job excluded = %v, want %v", excluded, tc.excluded)
				}

				if !tc.excluded && tc.name != "platform" && result.Authoritative {
					t.Fatalf("lost independent evidence: %+v", result)
				}

				if tc.name == "timeout" && !result.Requires(RecoveryGitHubTimeout) {
					t.Fatalf("lost timeout constraint: %+v", result)
				}
			}
		})
	}
}

func TestJobAgentConsensus(t *testing.T) {
	for _, tc := range []struct {
		name          string
		dispositions  []harness.Disposition
		confidences   []float64
		authoritative bool
		wantError     bool
	}{
		{
			name:          "agree",
			dispositions:  []harness.Disposition{harness.Transient, harness.Transient},
			confidences:   []float64{.95, .8},
			authoritative: true,
		},
		{
			name:          "blocked",
			dispositions:  []harness.Disposition{harness.Blocked, harness.Blocked},
			confidences:   []float64{1, .9},
			authoritative: true,
		},
		{
			name:         "disagree",
			dispositions: []harness.Disposition{harness.Transient, harness.NonTransient},
			confidences:  []float64{1, 1},
		},
		{
			name:         "weak",
			dispositions: []harness.Disposition{harness.Transient, harness.Transient},
			confidences:  []float64{1, .79},
		},
		{
			name:         "unknown",
			dispositions: []harness.Disposition{harness.Unknown, harness.Transient},
			confidences:  []float64{1, 1},
		},
		{
			name:      "error",
			wantError: true,
		},
	} {
		t.Run(tc.name, func(t *testing.T) {
			calls := 0
			agent := classifierFunc(func(_ context.Context, input Input) (Signal, error) {
				calls++

				if tc.wantError {
					return Signal{}, errProviderUnavailable
				}

				index := calls - 1
				if input.JobID != []string{"1", "2"}[index] {
					t.Fatalf("agent job=%s", input.JobID)
				}

				return Signal{
					Matched:     true,
					Disposition: tc.dispositions[index],
					Confidence:  tc.confidences[index],
					Evidence:    []string{"job " + input.JobID},
				}, nil
			})
			jobs := []JobEvidence{
				{
					ID:         "1",
					Conclusion: "failure",
					Complete:   true,
					Lines:      []string{"ambiguous"},
				},
				{
					ID:         "2",
					Conclusion: "failure",
					Complete:   true,
					Lines:      []string{"ambiguous"},
				},
			}
			input := Input{Finding: harness.Finding{Repository: "example/repo"}}

			result, _, err := New(Registry(), agent).ClassifyJobs(t.Context(), input, jobs, true)
			if (err != nil) != tc.wantError {
				t.Fatalf("classification error = %v, want error = %v", err, tc.wantError)
			}

			if result.Authoritative != tc.authoritative {
				t.Errorf("authoritative = %v, want %v", result.Authoritative, tc.authoritative)
			}

			if tc.wantError {
				if calls != 1 {
					t.Fatalf("calls=%d", calls)
				}

				return
			}

			if calls != 2 {
				t.Fatalf("calls=%d", calls)
			}

			if tc.authoritative && result.Confidence != min(tc.confidences[0], tc.confidences[1]) {
				t.Fatalf("confidence=%f", result.Confidence)
			}
		})
	}
}

func TestIncompleteEvidenceNeverInvokesAgent(t *testing.T) {
	for _, job := range []JobEvidence{
		{
			ID:                 "1",
			Conclusion:         "failure",
			Complete:           true,
			OmittedDiagnostics: true,
			Lines:              []string{"snapcraft internal error: ServerError()"},
		},
		{
			ID:              "1",
			Conclusion:      "failure",
			Complete:        true,
			EvidenceVersion: 99,
		},
		{
			ID:              "1",
			Conclusion:      "failure",
			Complete:        true,
			EvidenceVersion: EvidenceVersion,
			Lines:           []string{"failure"},
		},
		{
			ID:          "1",
			Conclusion:  "cancelled",
			Complete:    true,
			Annotations: []string{"The operation was canceled."},
		},
	} {
		result, _, err := New(Registry(), classifierFunc(func(context.Context, Input) (Signal, error) {
			t.Fatal("ineligible job invoked agent")

			return Signal{}, nil
		})).ClassifyJobs(t.Context(), Input{Finding: harness.Finding{Repository: "example/repo"}}, []JobEvidence{job}, true)
		if err != nil || result.Authoritative || !result.ReviewRequired {
			t.Fatalf("result=%+v err=%v", result, err)
		}
	}
}

func TestHistoricalSignalRecoveryDecoding(t *testing.T) {
	for _, policy := range []string{"", RecoveryPagesState, RecoveryGitHubTimeout, RecoverySnapcraftBadRequest, "future"} {
		payload, err := json.Marshal(map[string]any{
			"ClassifierID":  "historical",
			"Matched":       true,
			"Disposition":   "transient",
			"Confidence":    1,
			"Authoritative": true,
			"Recovery":      policy,
			"Validation":    []string{"desktop-entry"},
		})
		if err != nil {
			t.Fatalf("encode historical decision: %v", err)
		}

		var result Signal

		unmarshalErr := json.Unmarshal(payload, &result)
		if unmarshalErr != nil {
			t.Fatalf("decode historical decision: %v", unmarshalErr)
		}

		wantKnown := policy != "future"
		if result.KnownRecovery() != wantKnown {
			t.Errorf("policy %q recognized = %v, want %v", policy, result.KnownRecovery(), wantKnown)
		}

		if !result.Requires(RecoveryPolicy(policy)) {
			t.Errorf("legacy decision lost recovery requirement %q", policy)
		}

		if !slices.Equal(result.Validation, []string{"desktop-entry"}) {
			t.Errorf("legacy validators = %v, want [desktop-entry]", result.Validation)
		}
	}
}
