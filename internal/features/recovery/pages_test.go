package recovery

import (
	"context"
	"encoding/json"
	"errors"
	"slices"
	"strings"
	"testing"
)

var errDeploymentUnavailable = errors.New("404 deployment unavailable")

type pagesGateway struct {
	fakeGitHub
	status      string
	unavailable bool
	reads       []string
}

func (g *pagesGateway) Get(ctx context.Context, path string, target any) error {
	g.reads = append(g.reads, path)
	if strings.Contains(path, "/pages/deployments/") {
		if g.unavailable {
			return errDeploymentUnavailable
		}

		payload, err := json.Marshal(map[string]string{"status": g.status})
		if err != nil {
			return err
		}

		return json.Unmarshal(payload, target)
	}

	return g.fakeGitHub.Get(ctx, path, target)
}

func TestPagesChecksNeverMutateAndRequireTerminalEvidence(t *testing.T) {
	for _, test := range []struct {
		name, status, wantAction string
		conflict, unavailable    bool
	}{
		{
			name:       "succeed own deployment",
			status:     "succeed",
			wantAction: "resolved",
		},
		{
			name:       "succeed blocking deployment",
			status:     "succeed",
			conflict:   true,
			wantAction: "retry",
		},
		{
			name:       "deployment_queued own deployment",
			status:     "deployment_queued",
			wantAction: "wait",
		},
		{
			name:       "deployment_in_progress blocking deployment",
			status:     "deployment_in_progress",
			conflict:   true,
			wantAction: "wait",
		},
		{
			name:       "deployment_attempt_error own deployment",
			status:     "deployment_attempt_error",
			wantAction: "wait",
		},
		{
			name:       "deployment_failed own deployment",
			status:     "deployment_failed",
			wantAction: "review",
		},
		{
			name:       "deployment_content_failed own deployment",
			status:     "deployment_content_failed",
			wantAction: "review",
		},
		{
			name:       "deployment_cancelled own deployment",
			status:     "deployment_cancelled",
			wantAction: "review",
		},
		{
			name:       "deployment_lost own deployment",
			status:     "deployment_lost",
			wantAction: "review",
		},
		{
			name:       "deployment_failed blocking deployment",
			status:     "deployment_failed",
			conflict:   true,
			wantAction: "retry",
		},
		{
			name:       "deployment_content_failed blocking deployment",
			status:     "deployment_content_failed",
			conflict:   true,
			wantAction: "retry",
		},
		{
			name:       "not_found own deployment",
			status:     "not_found",
			wantAction: "review",
		},
		{
			name:       "unknown_status own deployment",
			status:     "unknown_status",
			wantAction: "review",
		},
		{
			name:       "unexpected-new-api-status own deployment",
			status:     "unexpected-new-api-status",
			wantAction: "review",
		},
		{
			name:       "queued alias",
			status:     "queued",
			wantAction: "wait",
		},
		{
			name:       "in progress alias",
			status:     "in_progress",
			wantAction: "wait",
		},
		{
			name:       "cancelled blocking deployment",
			status:     "deployment_cancelled",
			conflict:   true,
			wantAction: "retry",
		},
		{
			name:       "lost blocking deployment",
			status:     "deployment_lost",
			conflict:   true,
			wantAction: "retry",
		},
		{
			name:        "deployment unavailable",
			unavailable: true,
			wantAction:  "review",
		},
	} {
		t.Run(test.name, func(t *testing.T) {
			gateway := &pagesGateway{fakeGitHub: fakeGitHub{current: observedRun{Attempt: 1, HeadSHA: "abc", Status: "completed", Conclusion: "failure"}}, status: test.status, unavailable: test.unavailable}

			result, err := New(gateway).CheckPages(t.Context(), PagesInput{Run: RerunInput{Repository: "snapcrafters/example", RunID: 1, RunAttempt: 1, HeadSHA: "abc"}, DeploymentID: "exact-deployment", Conflict: test.conflict})

			var wantErr error
			if test.unavailable {
				wantErr = errDeploymentUnavailable
			}

			if !errors.Is(err, wantErr) {
				t.Errorf("CheckPages error = %v, want %v", err, wantErr)
			}

			if result.Action != test.wantAction {
				t.Errorf("action = %q, want %q", result.Action, test.wantAction)
			}

			if result.Status != test.status {
				t.Errorf("status = %q, want %q", result.Status, test.status)
			}

			wantReads := []string{"repos/snapcrafters/example/actions/runs/1", "repos/snapcrafters/example/pages/deployments/exact-deployment"}
			if !slices.Equal(gateway.reads, wantReads) {
				t.Errorf("reads = %v, want %v", gateway.reads, wantReads)
			}

			wantRequests := []recoveryRequest{{method: "GET", path: wantReads[0]}}
			if !slices.Equal(gateway.requests, wantRequests) {
				t.Errorf("run requests = %v, want %v; Pages must not mutate", gateway.requests, wantRequests)
			}
		})
	}
}

func TestPagesRunGuards(t *testing.T) {
	run := RerunInput{Repository: "snapcrafters/example", RunID: 1, RunAttempt: 1, HeadSHA: "abc"}
	failed := observedRun{Attempt: 1, HeadSHA: "abc", Status: "completed", Conclusion: "failure"}
	read := []string{"repos/snapcrafters/example/actions/runs/1"}

	tests := []struct {
		name             string
		input            PagesInput
		current          observedRun
		readErr, wantErr error
		wantAction       string
		wantReads        []string
	}{
		{
			name:       "changed head",
			input:      PagesInput{Run: run, DeploymentID: "abc"},
			current:    observedRun{Attempt: 2, HeadSHA: "different", Status: "completed", Conclusion: "success"},
			wantAction: "review",
			wantReads:  read,
		},
		{
			name:       "advanced attempt",
			input:      PagesInput{Run: run, DeploymentID: "abc"},
			current:    observedRun{Attempt: 2, HeadSHA: "abc"},
			wantAction: "resolved",
			wantReads:  read,
		},
		{
			name:       "successful attempt",
			input:      PagesInput{Run: run, DeploymentID: "abc"},
			current:    observedRun{Attempt: 1, HeadSHA: "abc", Status: "completed", Conclusion: "success"},
			wantAction: "resolved",
			wantReads:  read,
		},
		{
			name:       "success resolves despite older running coordinates",
			input:      PagesInput{Run: run, DeploymentID: "abc"},
			current:    observedRun{Attempt: 0, HeadSHA: "abc", Status: "in_progress", Conclusion: "success"},
			wantAction: "resolved",
			wantReads:  read,
		},
		{
			name:       "older attempt",
			input:      PagesInput{Run: run, DeploymentID: "abc"},
			current:    observedRun{Attempt: 0, HeadSHA: "abc", Status: "completed", Conclusion: "failure"},
			wantAction: "review",
			wantReads:  read,
		},
		{
			name:       "running",
			input:      PagesInput{Run: run, DeploymentID: "abc"},
			current:    observedRun{Attempt: 1, HeadSHA: "abc", Status: "in_progress", Conclusion: "failure"},
			wantAction: "review",
			wantReads:  read,
		},
		{
			name:       "untrusted deployment path",
			input:      PagesInput{Run: run, DeploymentID: "../../other-repo"},
			current:    failed,
			wantAction: "review",
		},
		{
			name:       "missing deployment",
			input:      PagesInput{Run: run},
			current:    failed,
			wantAction: "review",
		},
		{
			name:       "missing repository",
			input:      PagesInput{Run: RerunInput{RunID: 1, RunAttempt: 1, HeadSHA: "abc"}, DeploymentID: "abc"},
			current:    failed,
			wantAction: "review",
		},
		{
			name:       "missing run",
			input:      PagesInput{Run: RerunInput{Repository: run.Repository, RunAttempt: 1, HeadSHA: "abc"}, DeploymentID: "abc"},
			current:    failed,
			wantAction: "review",
		},
		{
			name:       "missing attempt",
			input:      PagesInput{Run: RerunInput{Repository: run.Repository, RunID: 1, HeadSHA: "abc"}, DeploymentID: "abc"},
			current:    failed,
			wantAction: "review",
		},
		{
			name:       "missing head",
			input:      PagesInput{Run: RerunInput{Repository: run.Repository, RunID: 1, RunAttempt: 1}, DeploymentID: "abc"},
			current:    failed,
			wantAction: "review",
		},
		{
			name:       "read unavailable",
			input:      PagesInput{Run: run, DeploymentID: "abc"},
			current:    failed,
			readErr:    errRecoveryGateway,
			wantErr:    errRecoveryGateway,
			wantAction: "review",
			wantReads:  read,
		},
		{
			name:       "read cancelled",
			input:      PagesInput{Run: run, DeploymentID: "abc"},
			current:    failed,
			readErr:    context.Canceled,
			wantErr:    context.Canceled,
			wantAction: "review",
			wantReads:  read,
		},
	}
	for _, test := range tests {
		t.Run(test.name, func(t *testing.T) {
			gateway := &pagesGateway{fakeGitHub: fakeGitHub{current: test.current, readErr: test.readErr}}

			result, err := New(gateway).CheckPages(t.Context(), test.input)
			if !errors.Is(err, test.wantErr) {
				t.Errorf("CheckPages error = %v, want %v", err, test.wantErr)
			}

			if result.Action != test.wantAction {
				t.Errorf("action = %q, want %q", result.Action, test.wantAction)
			}

			if result.Status != "" {
				t.Errorf("status = %q, want empty before deployment read", result.Status)
			}

			if !slices.Equal(gateway.reads, test.wantReads) {
				t.Errorf("reads = %v, want %v", gateway.reads, test.wantReads)
			}

			wantRequests := make([]recoveryRequest, len(test.wantReads))
			for i, path := range test.wantReads {
				wantRequests[i] = recoveryRequest{method: "GET", path: path}
			}

			if !slices.Equal(gateway.requests, wantRequests) {
				t.Errorf("requests = %v, want %v; guard must not mutate", gateway.requests, wantRequests)
			}
		})
	}
}
