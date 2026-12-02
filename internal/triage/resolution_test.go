package triage

import (
	"context"
	"errors"
	"math"
	"slices"
	"strconv"
	"testing"

	"hegel.dev/go/hegel"

	"github.com/clwsgruk/snapforge/internal/observation"
)

var errEvaluationFailed = errors.New("evaluation failed")

type fixedRule struct {
	id    string
	match Match
	err   error
}

func (r fixedRule) ID() string { return r.id }

func (fixedRule) Family() string { return "test" }

func (r fixedRule) Classify(context.Context, Input) (Match, error) { return r.match, r.err }

func TestResolverPreservesStrongDiagnosesAcrossRuleOrder(t *testing.T) {
	hegel.Test(t, func(ht *hegel.T) {
		confidence := float64(hegel.Draw(ht, hegel.Integers(80, 100))) / 100
		policy := hegel.Draw(ht, hegel.SampledFrom([]RecoveryPolicy{RecoveryOrdinary, RecoveryPagesState}))
		first := Match{
			Matched: true, Disposition: observation.Transient, Confidence: 1,
			Evidence: []string{"outage"}, Validation: []string{"github-workflow"},
		}
		second := Match{
			Matched: true, Disposition: observation.Transient, Confidence: confidence, Recovery: policy,
			Evidence: []string{"second", "outage"}, Validation: []string{"desktop-entry", "github-workflow"},
		}
		rules := []Rule{fixedRule{id: "first", match: first}, fixedRule{id: "second", match: second}}

		repeats := hegel.Draw(ht, hegel.Integers(0, 5))
		for i := range repeats {
			rules = append(rules, fixedRule{id: "duplicate-" + strconv.Itoa(i), match: first})
		}

		for i := len(rules) - 1; i > 0; i-- {
			j := hegel.Draw(ht, hegel.Integers(0, i))
			rules[i], rules[j] = rules[j], rules[i]
		}

		input := Input{Finding: observation.Finding{Repository: "example/repo"}}

		result, matches, err := New(rules, classifierFunc(func(context.Context, Input) (Signal, error) {
			ht.Fatal("strong diagnoses invoked the agent")

			return Signal{}, nil
		})).Classify(t.Context(), input)
		if err != nil || len(matches) != len(rules) {
			ht.Fatalf("lost recorded diagnoses: matches=%+v err=%v", matches, err)
		}

		for i, match := range matches {
			if match.ClassifierID != rules[i].ID() {
				ht.Fatalf("match %d: got %q, want %q", i, match.ClassifierID, rules[i].ID())
			}
		}

		evidence := slices.Clone(result.Evidence)
		slices.Sort(evidence)

		if !slices.Equal(evidence, []string{"outage", "second"}) || !slices.Equal(result.Validation, []string{"desktop-entry", "github-workflow"}) {
			ht.Fatalf("incorrect evidence or validator union: %+v", result)
		}

		if policy == RecoveryOrdinary {
			if !result.Authoritative || result.ReviewRequired || result.ClassifierID != rules[0].ID() ||
				result.Disposition != observation.Transient || result.Confidence != confidence ||
				result.Recovery != RecoveryOrdinary || !slices.Equal(result.Constraints, []RecoveryPolicy{RecoveryOrdinary}) {
				ht.Fatalf("incorrect consensus: %+v", result)
			}
		} else if result.Authoritative || !result.ReviewRequired || result.Disposition != observation.Unknown ||
			result.Recovery != RecoveryPagesState || !slices.Equal(result.Constraints, []RecoveryPolicy{RecoveryOrdinary, RecoveryPagesState}) {
			ht.Fatalf("lost recovery conflict: %+v", result)
		}
	})
}

func TestResolverReviewAndFallbackContracts(t *testing.T) {
	strong := Match{
		Matched:     true,
		Disposition: observation.Transient,
		Confidence:  1,
		Evidence:    []string{"strong"},
	}
	compiler := Match{
		Matched:                true,
		Disposition:            observation.Unknown,
		Confidence:             .6,
		Evidence:               []string{"compiler"},
		ConflictsWithAutomatic: true,
	}

	for _, tc := range []struct {
		name    string
		matches []Match
		calls   int
		review  bool
	}{
		{
			name:    "compiler-alone",
			matches: []Match{compiler},
			calls:   1,
		},
		{
			name:    "compiler-conflict",
			matches: []Match{compiler, strong},
			review:  true,
		},
		{
			name: "unconditional-review",
			matches: []Match{{
				Matched:     true,
				Disposition: observation.Unknown,
				HumanReview: true,
			}},
			review: true,
		},
		{
			name:    "strong",
			matches: []Match{strong},
		},
		{
			name: "weak",
			matches: []Match{{
				Matched:     true,
				Disposition: observation.Transient,
				Confidence:  .79,
			}},
			calls: 1,
		},
	} {
		t.Run(tc.name, func(t *testing.T) {
			calls := 0
			agent := classifierFunc(func(context.Context, Input) (Signal, error) {
				calls++

				return Signal{
					Matched:     true,
					Disposition: observation.Unknown,
				}, nil
			})
			rules := []Rule{}

			for i, m := range tc.matches {
				rules = append(rules, fixedRule{
					id:    string(rune('a' + i)),
					match: m,
				})
			}

			result, _, err := New(rules, agent).Classify(t.Context(), Input{Finding: observation.Finding{Repository: "example/repo"}})
			if err != nil || calls != tc.calls || result.ReviewRequired != tc.review {
				t.Fatalf("result=%+v calls=%d err=%v", result, calls, err)
			}
		})
	}
}

func TestRuleAndAgentErrorsFailClassification(t *testing.T) {
	input := Input{Finding: observation.Finding{Repository: "example/repo"}}

	for _, tc := range []struct {
		name    string
		service *Service
		wantErr error
	}{
		{name: "rule", service: New([]Rule{fixedRule{id: "failure", err: errEvaluationFailed}}, nil), wantErr: errEvaluationFailed},
		{name: "agent", service: New(nil, classifierFunc(func(context.Context, Input) (Signal, error) { return Signal{}, errEvaluationFailed })), wantErr: errEvaluationFailed},
		{name: "mismatched identity", service: New([]Rule{fixedRule{id: "rule", match: Match{Matched: true, ClassifierID: "different"}}}, nil), wantErr: errInvalidRuleIdentity},
		{name: "nonfinite rule confidence", service: New([]Rule{fixedRule{id: "rule", match: Match{Matched: true, Disposition: observation.Transient, Confidence: math.Inf(1)}}}, nil), wantErr: errInvalidConfidence},
		{name: "unsupported strong claim", service: New([]Rule{fixedRule{id: "rule", match: Match{Matched: true, Disposition: observation.Transient, Confidence: StrongConfidence}}}, nil), wantErr: errMissingEvidence},
	} {
		t.Run(tc.name, func(t *testing.T) {
			_, _, err := tc.service.Classify(t.Context(), input)
			if !errors.Is(err, tc.wantErr) {
				t.Errorf("error = %v, want %v", err, tc.wantErr)
			}
		})
	}
}

func TestAgentDiagnosisValidation(t *testing.T) {
	for _, tc := range []struct {
		name    string
		signal  Signal
		wantErr error
	}{
		{
			name:    "negative confidence",
			signal:  Signal{Disposition: observation.Transient, Confidence: -1},
			wantErr: errInvalidConfidence,
		},
		{
			name:    "confidence above one",
			signal:  Signal{Disposition: observation.Transient, Confidence: 1.01},
			wantErr: errInvalidConfidence,
		},
		{
			name:    "NaN confidence",
			signal:  Signal{Disposition: observation.Transient, Confidence: math.NaN()},
			wantErr: errInvalidConfidence,
		},
		{
			name:    "infinite confidence",
			signal:  Signal{Disposition: observation.Transient, Confidence: math.Inf(1)},
			wantErr: errInvalidConfidence,
		},
		{
			name:    "invalid disposition",
			signal:  Signal{Disposition: "invalid"},
			wantErr: errInvalidDisposition,
		},
		{
			name:    "missing evidence",
			signal:  Signal{Disposition: observation.Transient, Confidence: 1},
			wantErr: errMissingEvidence,
		},
		{
			name:    "whitespace evidence",
			signal:  Signal{Disposition: observation.Transient, Confidence: 1, Evidence: []string{" "}},
			wantErr: errMissingEvidence,
		},
		{
			name:    "special recovery",
			signal:  Signal{Disposition: observation.Transient, Recovery: RecoveryGitHubTimeout},
			wantErr: errInvalidAgentPolicy,
		},
		{
			name:    "unknown recovery",
			signal:  Signal{Disposition: observation.Transient, Recovery: "future-policy"},
			wantErr: errUnknownRecoveryPolicy,
		},
		{
			name:    "constraints",
			signal:  Signal{Disposition: observation.Transient, Constraints: []RecoveryPolicy{RecoveryOrdinary}},
			wantErr: errInvalidAgentPolicy,
		},
		{
			name:    "validators",
			signal:  Signal{Disposition: observation.Transient, Validation: []string{"desktop-entry"}},
			wantErr: errInvalidAgentPolicy,
		},
		{
			name:   "ordinary policy",
			signal: Signal{Disposition: observation.Transient, Confidence: 1, Evidence: []string{"diagnostic"}},
		},
		{
			name:   "below actionable threshold",
			signal: Signal{Disposition: observation.Transient, Confidence: StrongConfidence - .01},
		},
		{
			name:    "threshold requires evidence",
			signal:  Signal{Disposition: observation.Transient, Confidence: StrongConfidence},
			wantErr: errMissingEvidence,
		},
		{
			name:   "threshold with evidence",
			signal: Signal{Disposition: observation.Transient, Confidence: StrongConfidence, Evidence: []string{"diagnostic"}},
		},
	} {
		t.Run(tc.name, func(t *testing.T) {
			signal := tc.signal
			signal.Matched = true
			calls := 0
			service := New(nil, classifierFunc(func(context.Context, Input) (Signal, error) {
				calls++

				return signal, nil
			}))

			jobs := capturedJobs([]JobEvidence{{ID: "1", Conclusion: "failure", Complete: true, Lines: []string{"ambiguous"}}})

			_, _, err := service.ClassifyJobs(t.Context(), Input{Finding: observation.Finding{Repository: "example/repo"}}, jobs, true)
			if calls != 1 {
				t.Errorf("agent called %d times, want 1", calls)
			}

			if !errors.Is(err, tc.wantErr) {
				t.Errorf("error = %v, want %v", err, tc.wantErr)
			}
		})
	}
}

func TestRecoveryConflictsRetainEveryMatch(t *testing.T) {
	for _, tc := range []struct {
		name, path string
		lines      []string
		policies   []RecoveryPolicy
		matches    []string
		recovery   RecoveryPolicy
	}{
		{
			name: "pages",
			path: "dynamic/pages/pages-build-deployment",
			lines: []string{
				"No server is currently available to service your request",
				"Deployment failed, try again later.",
			},
			policies: []RecoveryPolicy{RecoveryOrdinary, RecoveryPagesState},
			matches:  []string{"github-pages-state", "github-pages-unavailable"}, recovery: RecoveryPagesState,
		},
		{
			name: "snapcraft",
			lines: []string{
				"snapcraft internal error: ServerError()",
				"snapcraft internal error: BadRequest()",
			},
			policies: []RecoveryPolicy{RecoveryOrdinary, RecoverySnapcraftBadRequest},
			matches:  []string{"snapcraft-bad-request", "snapcraft-service"},
		},
		{
			name:     "compiler",
			lines:    []string{"snapcraft internal error: ServerError()", "main.cpp:12:3: error: broken"},
			policies: []RecoveryPolicy{RecoveryOrdinary}, matches: []string{"build-diagnostic", "snapcraft-service"},
		},
	} {
		t.Run(tc.name, func(t *testing.T) {
			for _, reverse := range []bool{false, true} {
				lines := slices.Clone(tc.lines)
				if reverse {
					slices.Reverse(lines)
				}

				input := Input{
					Finding:      observation.Finding{Repository: "example/repo"},
					WorkflowPath: tc.path,
				}
				agent := classifierFunc(func(context.Context, Input) (Signal, error) {
					t.Fatal("conflict invoked agent")

					return Signal{}, nil
				})

				jobs := capturedJobs([]JobEvidence{{ID: "1", Conclusion: "failure", Complete: true, Lines: lines}})

				result, audit, err := New(Registry(), agent).ClassifyJobs(t.Context(), input, jobs, true)
				if err != nil {
					t.Fatalf("classify conflicting evidence: %v", err)
				}

				if result.Authoritative || !result.ReviewRequired || result.Disposition != observation.Unknown ||
					result.ClassifierID != "mixed-job-evidence" || result.Recovery != tc.recovery || len(result.Validation) != 0 {
					t.Errorf("conflict must require review: %+v", result)
				}

				if len(audit) != 1 || audit[0].ExcludedReason != "" || !slices.Equal(matchIDs(audit[0].Matches), tc.matches) {
					t.Errorf("lost contributing diagnoses: %+v, want %v", audit, tc.matches)
				}

				if !slices.Contains(result.Evidence, lines[0]) || !slices.Contains(result.Evidence, lines[1]) {
					t.Errorf("conflict lost evidence: %v", result.Evidence)
				}

				if !slices.Equal(result.Constraints, tc.policies) {
					t.Errorf("constraints = %v, want %v", result.Constraints, tc.policies)
				}
			}
		})
	}
}
