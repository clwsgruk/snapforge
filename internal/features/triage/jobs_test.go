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
		name               string
		annotations        []string
		complete           bool
		id                 string
		wantExcludedReason string
		wantAuthoritative  bool
		wantReview         bool
		wantConstraints    []RecoveryPolicy
	}{
		{
			name:               "dependent",
			annotations:        []string{dependent, "The operation was canceled."},
			complete:           true,
			id:                 "2",
			wantExcludedReason: "dependent-matrix-cancellation",
			wantAuthoritative:  true,
			wantConstraints:    []RecoveryPolicy{RecoveryOrdinary},
		},
		{
			name: "dependent with wrapper and runner notice",
			annotations: []string{
				dependent, "Process completed with exit code 1.",
				`"The ubuntu-latest label will migrate to Ubuntu 26 beginning October 19, 2026. For more information, see https://github.com/actions/runner-images/issues/14748"`,
			},
			complete:           true,
			id:                 "2",
			wantExcludedReason: "dependent-matrix-cancellation",
			wantAuthoritative:  true,
			wantConstraints:    []RecoveryPolicy{RecoveryOrdinary},
		},
		{
			name:            "independent exit code",
			annotations:     []string{dependent, "Process completed with exit code 128."},
			complete:        true,
			id:              "2",
			wantReview:      true,
			wantConstraints: []RecoveryPolicy{RecoveryOrdinary},
		},
		{
			name:            "timeout",
			wantReview:      true,
			wantConstraints: []RecoveryPolicy{RecoveryOrdinary, RecoveryGitHubTimeout},
			annotations:     []string{dependent, "The job has exceeded the maximum execution time of 6h0m0s"},
			complete:        true,
			id:              "2",
		},
		{
			name:              "platform",
			wantAuthoritative: true,
			wantConstraints:   []RecoveryPolicy{RecoveryOrdinary},
			annotations:       []string{dependent, "GitHub Actions has encountered an internal error when running your job."},
			complete:          true,
			id:                "2",
		},
		{
			name:            "unknown",
			wantReview:      true,
			wantConstraints: []RecoveryPolicy{RecoveryOrdinary},
			annotations:     []string{dependent, "An independent failure occurred"},
			complete:        true,
			id:              "2",
		},
		{
			name:            "truncated",
			wantReview:      true,
			wantConstraints: []RecoveryPolicy{RecoveryOrdinary},
			annotations:     []string{dependent},
			id:              "2",
		},
		{
			name:            "missing-id",
			wantReview:      true,
			wantConstraints: []RecoveryPolicy{RecoveryOrdinary},
			annotations:     []string{dependent},
			complete:        true,
		},
	} {
		t.Run(tc.name, func(t *testing.T) {
			for _, order := range []struct {
				name    string
				reverse bool
			}{{name: "forward"}, {name: "reversed", reverse: true}} {
				t.Run(order.name, func(t *testing.T) {
					annotations := slices.Clone(tc.annotations)
					if order.reverse {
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

					if results[1].ExcludedReason != tc.wantExcludedReason {
						t.Errorf("excluded reason = %q, want %q", results[1].ExcludedReason, tc.wantExcludedReason)
					}

					if result.Authoritative != tc.wantAuthoritative {
						t.Errorf("authoritative = %v, want %v", result.Authoritative, tc.wantAuthoritative)
					}

					if result.ReviewRequired != tc.wantReview {
						t.Errorf("review required = %v, want %v", result.ReviewRequired, tc.wantReview)
					}

					if !slices.Equal(result.Constraints, tc.wantConstraints) {
						t.Errorf("constraints = %v, want %v", result.Constraints, tc.wantConstraints)
					}
				})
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
		wantErr       error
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
			name:    "error",
			wantErr: errProviderUnavailable,
		},
	} {
		t.Run(tc.name, func(t *testing.T) {
			calls := 0
			agent := classifierFunc(func(_ context.Context, input Input) (Signal, error) {
				calls++

				if tc.wantErr != nil {
					return Signal{}, tc.wantErr
				}

				index := calls - 1
				if index >= len(tc.dispositions) || index >= len(tc.confidences) || index >= 2 {
					t.Fatalf("unexpected agent call %d", calls)
				}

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
			if !errors.Is(err, tc.wantErr) {
				t.Fatalf("classification error = %v, want %v", err, tc.wantErr)
			}

			if result.Authoritative != tc.authoritative {
				t.Errorf("authoritative = %v, want %v", result.Authoritative, tc.authoritative)
			}

			if tc.wantErr != nil {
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
	for _, tc := range []struct {
		name      string
		policy    RecoveryPolicy
		wantKnown bool
	}{
		{name: "ordinary", policy: RecoveryOrdinary, wantKnown: true},
		{name: "pages state", policy: RecoveryPagesState, wantKnown: true},
		{name: "GitHub timeout", policy: RecoveryGitHubTimeout, wantKnown: true},
		{name: "bad request", policy: RecoverySnapcraftBadRequest, wantKnown: true},
		{name: "future policy", policy: "future", wantKnown: false},
	} {
		t.Run(tc.name, func(t *testing.T) {
			payload, err := json.Marshal(map[string]any{
				"ClassifierID":  "historical",
				"Matched":       true,
				"Disposition":   "transient",
				"Confidence":    1,
				"Authoritative": true,
				"Recovery":      tc.policy,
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

			if result.KnownRecovery() != tc.wantKnown {
				t.Errorf("policy %q recognized = %v, want %v", tc.policy, result.KnownRecovery(), tc.wantKnown)
			}

			if !result.Requires(tc.policy) {
				t.Errorf("legacy decision lost recovery requirement %q", tc.policy)
			}

			if !slices.Equal(result.Validation, []string{"desktop-entry"}) {
				t.Errorf("legacy validators = %v, want [desktop-entry]", result.Validation)
			}
		})
	}
}
