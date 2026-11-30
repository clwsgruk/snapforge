package collection

import (
	"context"
	"slices"
	"strings"
	"testing"
	"time"

	"github.com/clwsgruk/snapforge/internal/features/triage"
	"github.com/clwsgruk/snapforge/internal/snapshot"
)

func TestCollectedClassificationReplay(t *testing.T) {
	for _, fixture := range loadClassificationReplays(t) {
		t.Run(fixture.ID, func(t *testing.T) {
			const observationRef = "scan:scan-replay:batch-0001:snapcrafters/example"

			observation := collectReplayObservation(t, fixture.collectionInput())
			if fixture.Legacy {
				removeReplayLineProvenance(observation)
			}

			findings, err := ExtractFindings("snapcrafters/example", observationRef, observation, time.Now().UTC().Truncate(time.Second))
			if err != nil || len(findings) != 1 {
				t.Fatalf("extract replay findings: got %d, want 1: %v", len(findings), err)
			}

			run, details, err := findingRun(findings[0], observation)
			if err != nil {
				t.Fatalf("bind replay evidence to failed run: %v", err)
			}

			evidence, err := snapshot.DecodeJobEvidence(details["job_evidence"])
			if err != nil {
				t.Fatalf("decode replay evidence: %v", err)
			}

			complete, _ := details["evidence_complete"].(bool)
			agent := &replayClassifier{outputs: fixture.Agent}
			service := triage.New(triage.Registry(), agent)
			signal, jobs, err := service.ClassifyJobs(t.Context(), triage.Input{
				Finding: findings[0], BaseSHA: run.HeadSHA, WorkflowPath: run.Path,
			}, assessmentJobs(evidence), complete)

			want := fixture.Expected
			if agent.calls != want.AgentCalls {
				t.Errorf("agent calls = %d, want %d", agent.calls, want.AgentCalls)
			}

			if want.Error != "" {
				if err == nil || !strings.Contains(err.Error(), want.Error) {
					t.Errorf("classification error = %v, want error containing %q", err, want.Error)
				}

				return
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

// removeReplayLineProvenance recreates the flat excerpts used by the older
// evidence format while exercising the same current classification rules.
func removeReplayLineProvenance(observation map[string]any) {
	for _, run := range objectList(observation["failed_runs"]) {
		details, _ := run["details"].(map[string]any)
		for _, job := range objectList(details["job_evidence"]) {
			delete(job, "line_sources")
			delete(job, "evidence_version")
			delete(job, "omitted_diagnostics")
		}
	}
}

// replayClassifier abstains after the supplied responses have been consumed.
// Every case asserts the exact call count, including cases expecting no fallback.
type replayClassifier struct {
	outputs []triage.Signal
	calls   int
}

func (*replayClassifier) ID() string { return "agent:replay" }

func (r *replayClassifier) Classify(context.Context, triage.Input) (triage.Signal, error) {
	index := r.calls

	r.calls++
	if index >= len(r.outputs) {
		return triage.Signal{}, nil
	}

	return r.outputs[index], nil
}
