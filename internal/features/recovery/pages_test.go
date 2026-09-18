package recovery

import (
	"context"
	"encoding/json"
	"errors"
	"fmt"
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
		status, want          string
		conflict, unavailable bool
	}{
		{status: "succeed", want: "resolved"},
		{status: "succeed", conflict: true, want: "retry"},
		{status: "deployment_queued", want: "wait"},
		{status: "deployment_in_progress", conflict: true, want: "wait"},
		{status: "deployment_attempt_error", want: "wait"},
		{status: "deployment_failed", want: "review"},
		{status: "deployment_content_failed", want: "review"},
		{status: "deployment_cancelled", want: "review"},
		{status: "deployment_lost", want: "review"},
		{status: "deployment_failed", conflict: true, want: "retry"},
		{status: "deployment_content_failed", conflict: true, want: "retry"},
		{status: "not_found", want: "review"},
		{status: "unknown_status", want: "review"},
		{status: "unexpected-new-api-status", want: "review"},
		{unavailable: true, want: "review"},
	} {
		t.Run(fmt.Sprintf("%s-conflict-%t-unavailable-%t", test.status, test.conflict, test.unavailable), func(t *testing.T) {
			gateway := &pagesGateway{fakeGitHub: fakeGitHub{attempt: 1}, status: test.status, unavailable: test.unavailable}

			result, err := New(gateway).CheckPages(t.Context(), PagesInput{Run: RerunInput{Repository: "snapcrafters/example", RunID: 1, RunAttempt: 1, HeadSHA: "abc"}, DeploymentID: "exact-deployment", Conflict: test.conflict})
			if (err != nil) != test.unavailable || result.Action != test.want || gateway.writes != 0 {
				t.Fatalf("result=%+v err=%v writes=%d", result, err, gateway.writes)
			}

			if len(gateway.reads) != 2 || gateway.reads[1] != "repos/snapcrafters/example/pages/deployments/exact-deployment" {
				t.Fatalf("reads=%v", gateway.reads)
			}
		})
	}
}

func TestPagesAdvancedAttemptAndUntrustedIdentity(t *testing.T) {
	gateway := &pagesGateway{fakeGitHub: fakeGitHub{attempt: 2}}
	input := PagesInput{Run: RerunInput{Repository: "snapcrafters/example", RunID: 1, RunAttempt: 1, HeadSHA: "abc"}, DeploymentID: "abc"}

	result, err := New(gateway).CheckPages(t.Context(), input)
	if err != nil || result.Action != "resolved" || len(gateway.reads) != 1 {
		t.Fatalf("result=%+v err=%v reads=%v", result, err, gateway.reads)
	}

	input.DeploymentID = "../../other-repo"

	result, err = New(gateway).CheckPages(t.Context(), input)
	if err != nil || result.Action != "review" || len(gateway.reads) != 1 {
		t.Fatalf("invalid identity result=%+v err=%v reads=%v", result, err, gateway.reads)
	}
}
