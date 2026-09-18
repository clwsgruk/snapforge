package recovery

import (
	"context"
	"encoding/json"
	"errors"
	"slices"
	"testing"
)

var (
	errRecoveryGateway     = errors.New("recovery gateway unavailable")
	errUnexpectedRerunBody = errors.New("rerun request body must be nil")
)

type observedRun struct {
	Attempt    int    `json:"run_attempt"`
	HeadSHA    string `json:"head_sha"`
	Status     string `json:"status"`
	Conclusion string `json:"conclusion"`
}

type recoveryRequest struct{ method, path string }

type fakeGitHub struct {
	current           observedRun
	readErr, writeErr error
	requests          []recoveryRequest
}

func (f *fakeGitHub) Get(_ context.Context, path string, target any) error {
	f.requests = append(f.requests, recoveryRequest{method: "GET", path: path})
	if f.readErr != nil {
		return f.readErr
	}

	data, err := json.Marshal(f.current)
	if err != nil {
		return err
	}

	return json.Unmarshal(data, target)
}

func (f *fakeGitHub) Do(_ context.Context, method, path string, body any) error {
	f.requests = append(f.requests, recoveryRequest{method: method, path: path})

	if body != nil {
		return errUnexpectedRerunBody
	}

	return f.writeErr
}

func TestRerunPolicy(t *testing.T) {
	input := RerunInput{Repository: "snapcrafters/example", RunID: 42, RunAttempt: 1, HeadSHA: "abc"}
	failed := observedRun{Attempt: 1, HeadSHA: "abc", Status: "completed", Conclusion: "failure"}
	path := "repos/snapcrafters/example/actions/runs/42"
	read := []recoveryRequest{{method: "GET", path: path}}
	failedJobs := []recoveryRequest{{method: "GET", path: path}, {method: "POST", path: path + "/rerun-failed-jobs"}}
	workflow := []recoveryRequest{{method: "GET", path: path}, {method: "POST", path: path + "/rerun"}}
	observed := RerunResult{RunID: 42, RunURL: "https://github.com/snapcrafters/example/actions/runs/42", TriggeringAttempt: 1, CurrentAttempt: 1}
	requested := observed
	requested.Requested = true
	advanced := observed
	advanced.CurrentAttempt = 2

	tests := []struct {
		name                       string
		input                      RerunInput
		current                    observedRun
		operator, nilGateway       bool
		readErr, writeErr, wantErr error
		wantResult                 RerunResult
		wantRequests               []recoveryRequest
	}{
		{
			name:         "automatic failure",
			input:        input,
			current:      failed,
			wantResult:   requested,
			wantRequests: failedJobs,
		},
		{
			name:         "operator failure",
			input:        input,
			current:      failed,
			operator:     true,
			wantResult:   requested,
			wantRequests: workflow,
		},
		{
			name:         "automatic cancellation ignored",
			input:        input,
			current:      observedRun{Attempt: 1, HeadSHA: "abc", Status: "completed", Conclusion: "cancelled"},
			wantResult:   observed,
			wantRequests: read,
		},
		{
			name:         "operator cancellation",
			input:        input,
			current:      observedRun{Attempt: 1, HeadSHA: "abc", Status: "completed", Conclusion: "cancelled"},
			operator:     true,
			wantResult:   requested,
			wantRequests: workflow,
		},
		{
			name:         "authoritative cancelled timeout",
			input:        RerunInput{Repository: input.Repository, RunID: 42, RunAttempt: 1, HeadSHA: "abc", AllowTimeout: true},
			current:      observedRun{Attempt: 1, HeadSHA: "abc", Status: "completed", Conclusion: "cancelled"},
			wantResult:   requested,
			wantRequests: failedJobs,
		},
		{
			name:         "authoritative timed out",
			input:        RerunInput{Repository: input.Repository, RunID: 42, RunAttempt: 1, HeadSHA: "abc", AllowTimeout: true},
			current:      observedRun{Attempt: 1, HeadSHA: "abc", Status: "completed", Conclusion: "timed_out"},
			wantResult:   requested,
			wantRequests: failedJobs,
		},
		{
			name:         "timeout lacks authority",
			input:        input,
			current:      observedRun{Attempt: 1, HeadSHA: "abc", Status: "completed", Conclusion: "timed_out"},
			wantErr:      errChangedRunAttempt,
			wantRequests: read,
		},
		{
			name:         "operator timeout lacks authority",
			input:        input,
			current:      observedRun{Attempt: 1, HeadSHA: "abc", Status: "completed", Conclusion: "timed_out"},
			operator:     true,
			wantErr:      errChangedRunAttempt,
			wantRequests: read,
		},
		{
			name:         "head guard precedes advanced attempt",
			input:        input,
			current:      observedRun{Attempt: 2, HeadSHA: "different", Status: "completed", Conclusion: "failure"},
			wantErr:      errChangedRunHead,
			wantRequests: read,
		},
		{
			name:         "already advanced",
			input:        input,
			current:      observedRun{Attempt: 2, HeadSHA: "abc", Status: "in_progress"},
			wantResult:   advanced,
			wantRequests: read,
		},
		{
			name:         "older attempt",
			input:        input,
			current:      observedRun{Attempt: 0, HeadSHA: "abc", Status: "completed", Conclusion: "failure"},
			wantErr:      errChangedRunAttempt,
			wantRequests: read,
		},
		{
			name:         "running",
			input:        input,
			current:      observedRun{Attempt: 1, HeadSHA: "abc", Status: "in_progress", Conclusion: "failure"},
			wantErr:      errChangedRunAttempt,
			wantRequests: read,
		},
		{
			name:         "success",
			input:        input,
			current:      observedRun{Attempt: 1, HeadSHA: "abc", Status: "completed", Conclusion: "success"},
			wantErr:      errChangedRunAttempt,
			wantRequests: read,
		},
		{
			name:    "missing repository",
			input:   RerunInput{RunID: 42, RunAttempt: 1, HeadSHA: "abc"},
			current: failed,
			wantErr: errInvalidRerunInput,
		},
		{
			name:    "missing run",
			input:   RerunInput{Repository: input.Repository, RunAttempt: 1, HeadSHA: "abc"},
			current: failed,
			wantErr: errInvalidRerunInput,
		},
		{
			name:    "missing attempt",
			input:   RerunInput{Repository: input.Repository, RunID: 42, HeadSHA: "abc"},
			current: failed,
			wantErr: errInvalidRerunInput,
		},
		{
			name:    "missing head",
			input:   RerunInput{Repository: input.Repository, RunID: 42, RunAttempt: 1},
			current: failed,
			wantErr: errInvalidRerunInput,
		},
		{
			name:       "nil gateway",
			input:      input,
			current:    failed,
			nilGateway: true,
			wantErr:    errInvalidRerunInput,
		},
		{
			name:         "read unavailable",
			input:        input,
			current:      failed,
			readErr:      errRecoveryGateway,
			wantErr:      errRecoveryGateway,
			wantRequests: read,
		},
		{
			name:         "write unavailable",
			input:        input,
			current:      failed,
			writeErr:     errRecoveryGateway,
			wantErr:      errRecoveryGateway,
			wantRequests: failedJobs,
		},
		{
			name:         "read cancellation",
			input:        input,
			current:      failed,
			readErr:      context.Canceled,
			wantErr:      context.Canceled,
			wantRequests: read,
		},
		{
			name:         "write cancellation",
			input:        input,
			current:      failed,
			writeErr:     context.Canceled,
			wantErr:      context.Canceled,
			wantRequests: failedJobs,
		},
	}
	for _, test := range tests {
		t.Run(test.name, func(t *testing.T) {
			github := &fakeGitHub{current: test.current, readErr: test.readErr, writeErr: test.writeErr}

			var gateway GitHub = github
			if test.nilGateway {
				gateway = nil
			}

			rerunner := New(gateway)

			var (
				result RerunResult
				err    error
			)
			if test.operator {
				result, err = rerunner.RerunWorkflow(t.Context(), test.input)
			} else {
				result, err = rerunner.RerunFailedJobs(t.Context(), test.input)
			}

			if !errors.Is(err, test.wantErr) {
				t.Errorf("rerun error = %v, want %v", err, test.wantErr)
			}

			if result != test.wantResult {
				t.Errorf("rerun result = %+v, want %+v", result, test.wantResult)
			}

			if !slices.Equal(github.requests, test.wantRequests) {
				t.Errorf("requests = %v, want %v", github.requests, test.wantRequests)
			}
		})
	}
}

func TestOperatorOverrideRerunsEntireCancelledWorkflow(t *testing.T) {
	github := &fakeGitHub{current: observedRun{Attempt: 1, HeadSHA: "abc", Status: "completed", Conclusion: "cancelled"}}
	input := RerunInput{Repository: "snapcrafters/example", RunID: 42, RunAttempt: 1, HeadSHA: "abc"}
	expected := RerunResult{RunID: 42, RunURL: "https://github.com/snapcrafters/example/actions/runs/42", TriggeringAttempt: 1, CurrentAttempt: 1}

	result, err := New(github).RerunFailedJobs(t.Context(), input)
	if err != nil {
		t.Fatalf("automatic rerun error = %v", err)
	}

	if result != expected {
		t.Errorf("automatic result = %+v, want %+v", result, expected)
	}

	if len(github.requests) != 1 {
		t.Fatalf("automatic requests = %v, want one read", github.requests)
	}

	result, err = New(github).RerunWorkflow(t.Context(), input)
	if err != nil {
		t.Fatalf("operator rerun error = %v", err)
	}

	expected.Requested = true
	if result != expected {
		t.Errorf("operator result = %+v, want %+v", result, expected)
	}

	want := []recoveryRequest{{method: "GET", path: "repos/snapcrafters/example/actions/runs/42"}, {method: "GET", path: "repos/snapcrafters/example/actions/runs/42"}, {method: "POST", path: "repos/snapcrafters/example/actions/runs/42/rerun"}}
	if !slices.Equal(github.requests, want) {
		t.Errorf("requests = %v, want %v", github.requests, want)
	}
}
