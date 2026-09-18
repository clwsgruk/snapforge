package recovery

import (
	"context"
	"encoding/json"
	"testing"
)

type fakeGitHub struct {
	attempt    int
	conclusion string
	writes     int
	writePath  string
}

func (f *fakeGitHub) Get(_ context.Context, _ string, target any) error {
	conclusion := f.conclusion
	if conclusion == "" {
		conclusion = "failure"
	}

	data, _ := json.Marshal(map[string]any{"run_attempt": f.attempt, "head_sha": "abc", "status": "completed", "conclusion": conclusion}) // These scalar test values are always JSON encodable.

	return json.Unmarshal(data, target)
}

func (f *fakeGitHub) Do(_ context.Context, _, path string, _ any) error {
	f.writes++
	f.writePath = path

	return nil
}

func TestRerunDetectsAlreadyAdvancedAttempt(t *testing.T) {
	t.Parallel()

	github := &fakeGitHub{attempt: 2}

	result, err := New(github).RerunFailedJobs(t.Context(), RerunInput{Repository: "snapcrafters/example", RunID: 1, RunAttempt: 1, HeadSHA: "abc"})
	if err != nil || result.Requested || github.writes != 0 {
		t.Fatalf("RerunFailedJobs() = %#v, %v, writes %d; want prior request detection", result, err, github.writes)
	}

	if result.RunID != 1 || result.TriggeringAttempt != 1 || result.CurrentAttempt != 2 {
		t.Fatalf("RerunFailedJobs() coordinates = %#v, want run 1 from attempt 1 now at 2", result)
	}
}

func TestOperatorOverrideRerunsEntireCancelledWorkflow(t *testing.T) {
	t.Parallel()

	github := &fakeGitHub{attempt: 1, conclusion: "cancelled"}
	input := RerunInput{Repository: "snapcrafters/example", RunID: 42, RunAttempt: 1, HeadSHA: "abc"}

	result, err := New(github).RerunFailedJobs(t.Context(), input)
	if err != nil || result.Requested || github.writes != 0 {
		t.Fatalf("RerunFailedJobs() = %#v, %v, writes=%d; want cancelled run ignored", result, err, github.writes)
	}

	result, err = New(github).RerunWorkflow(t.Context(), input)
	if err != nil || !result.Requested || github.writes != 1 || github.writePath != "repos/snapcrafters/example/actions/runs/42/rerun" {
		t.Fatalf("RerunWorkflow() = %#v, %v, writes=%d path=%q", result, err, github.writes, github.writePath)
	}
}

func TestFailedJobRerunAllowsAuthoritativelyTimedOutConclusion(t *testing.T) {
	for _, conclusion := range []string{"cancelled", "timed_out"} {
		t.Run(conclusion, func(t *testing.T) {
			t.Parallel()

			github := &fakeGitHub{attempt: 1, conclusion: conclusion}
			input := RerunInput{
				Repository: "snapcrafters/example", RunID: 42, RunAttempt: 1, HeadSHA: "abc", AllowTimeout: true,
			}

			result, err := New(github).RerunFailedJobs(t.Context(), input)
			if err != nil || !result.Requested || github.writes != 1 || github.writePath != "repos/snapcrafters/example/actions/runs/42/rerun-failed-jobs" {
				t.Fatalf("RerunFailedJobs() = %#v, %v, writes=%d path=%q", result, err, github.writes, github.writePath)
			}
		})
	}
}
