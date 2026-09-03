package recovery

import (
	"context"
	"encoding/json"
	"testing"
)

type fakeGitHub struct {
	attempt int
	writes  int
}

func (f *fakeGitHub) Get(_ context.Context, _ string, target any) error {
	data, _ := json.Marshal(map[string]any{"run_attempt": f.attempt, "head_sha": "abc", "status": "completed", "conclusion": "failure"})
	return json.Unmarshal(data, target)
}
func (f *fakeGitHub) Do(_ context.Context, _, _ string, _ any) error { f.writes++; return nil }

func TestRerunDetectsAlreadyAdvancedAttempt(t *testing.T) {
	t.Parallel()
	github := &fakeGitHub{attempt: 2}
	result, err := NewRerunner(github).RerunFailedJobs(t.Context(), RerunInput{Repository: "snapcrafters/example", RunID: 1, RunAttempt: 1, HeadSHA: "abc"})
	if err != nil || result.Requested || github.writes != 0 {
		t.Fatalf("RerunFailedJobs() = %#v, %v, writes %d; want prior request detection", result, err, github.writes)
	}
}
