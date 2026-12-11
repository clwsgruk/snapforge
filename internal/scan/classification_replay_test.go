package scan

import (
	"context"
	"slices"
	"testing"
	"time"

	"github.com/clwsgruk/snapforge/internal/databranch"
	"github.com/clwsgruk/snapforge/internal/triage"
)

func TestCollectedClassificationReplay(t *testing.T) {
	for _, fixture := range loadClassificationReplays(t) {
		t.Run(fixture.ID, func(t *testing.T) {
			const observationRef = "scan:scan-replay:batch-0001:snapcrafters/example"

			observation := collectReplayObservation(t, fixture)

			findings, err := ExtractFindings("snapcrafters/example", observationRef, observation, time.Now().UTC().Truncate(time.Second))
			if err != nil || len(findings) != 1 {
				t.Fatalf("extract replay findings: got %d, want 1: %v", len(findings), err)
			}

			run, details, err := findingRun(findings[0], observation)
			if err != nil {
				t.Fatalf("bind replay evidence to failed run: %v", err)
			}

			evidence, err := databranch.DecodeJobEvidence(details["job_evidence"])
			if err != nil {
				t.Fatalf("decode replay evidence: %v", err)
			}

			complete, _ := details["evidence_complete"].(bool)
			agent := &replayClassifier{}
			service := triage.New(triage.Registry(), agent)
			signal, jobs, err := service.ClassifyJobs(t.Context(), triage.Input{
				Finding: findings[0], BaseSHA: run.HeadSHA, WorkflowPath: run.Path, RunAttempt: run.Attempt,
			}, assessmentJobs(evidence), complete)

			want := fixture.Expected
			if agent.calls != want.AgentCalls {
				t.Errorf("agent calls = %d, want %d", agent.calls, want.AgentCalls)
			}

			if err != nil {
				t.Fatalf("classify collected evidence: %v", err)
			}

			assertReplayAssessment(t, signal, jobs, want)
		})
	}
}

func assertReplayAssessment(t *testing.T, signal triage.Signal, jobs []triage.JobResult, want replayExpectation) {
	t.Helper()

	if signal.ClassifierID != want.Classifier {
		t.Errorf("selected classifier = %q, want %q", signal.ClassifierID, want.Classifier)
	}

	if signal.Disposition != want.Disposition {
		t.Errorf("disposition = %q, want %q", signal.Disposition, want.Disposition)
	}

	if signal.Authoritative != want.Authoritative {
		t.Errorf("authoritative = %t, want %t", signal.Authoritative, want.Authoritative)
	}

	if signal.Recovery != want.Recovery {
		t.Errorf("recovery = %q, want %q", signal.Recovery, want.Recovery)
	}

	if !slices.Equal(signal.Constraints, want.Constraints) {
		t.Errorf("recovery constraints = %v, want %v", signal.Constraints, want.Constraints)
	}

	if !slices.Equal(signal.Validation, want.Validators) {
		t.Errorf("required validators = %v, want %v", signal.Validation, want.Validators)
	}

	matches, excluded := replayJobIdentities(jobs)
	if !slices.Equal(matches, want.Matches) {
		t.Errorf("matched rules = %v, want %v", matches, want.Matches)
	}

	if !slices.Equal(excluded, want.Excluded) {
		t.Errorf("excluded jobs = %v, want %v", excluded, want.Excluded)
	}
}

func replayJobIdentities(jobs []triage.JobResult) (matches, excluded []string) {
	for _, job := range jobs {
		if job.ExcludedReason != "" {
			excluded = append(excluded, job.Job.ID)
		}

		for _, match := range job.Matches {
			matches = append(matches, match.ClassifierID)
		}
	}

	slices.Sort(matches)
	slices.Sort(excluded)

	return slices.Compact(matches), excluded
}

// replayClassifier records how often the collected evidence needs an agent.
type replayClassifier struct{ calls int }

func (*replayClassifier) ID() string { return "agent:replay" }

func (r *replayClassifier) Classify(context.Context, triage.Input) (triage.Signal, error) {
	r.calls++

	return triage.Signal{}, nil
}
