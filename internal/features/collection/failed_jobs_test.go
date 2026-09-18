package collection

import (
	"context"
	"encoding/json"
	"errors"
	"fmt"
	"strings"
	"testing"
)

var errLogsExpired = errors.New("logs expired")

type failedJobGateway struct {
	paths    []string
	logs     []string
	logError error
}

func (g *failedJobGateway) Get(_ context.Context, path string, target any) error {
	g.paths = append(g.paths, path)
	if strings.Contains(path, "/annotations?") {
		return json.Unmarshal([]byte(`[]`), target)
	}

	return json.Unmarshal([]byte(`{"jobs":[
		{"id":101288813001,"name":"Release (amd64)","conclusion":"success","check_run_url":"https://api.github.com/repos/snapcrafters/audacity/check-runs/101288813001"},
		{"id":101288812850,"name":"Release (arm64)","conclusion":"failure","html_url":"https://github.com/snapcrafters/audacity/actions/runs/33958786670/job/101288812850","check_run_url":"https://api.github.com/repos/snapcrafters/audacity/check-runs/101288812850"},
		{"id":101293789363,"name":"Call for testing","conclusion":"skipped"}
	]}`), target)
}

func (g *failedJobGateway) JobLog(_ context.Context, repository, id string) (string, error) {
	g.logs = append(g.logs, repository+":"+id)
	if id != "101288812850" {
		return "Error: Instance is not running\nCommand errors (if any): b''\n97% built", nil
	}

	if g.logError != nil {
		return "", g.logError
	}

	return strings.Repeat("Command errors (if any): b''\n", 1000) + "snapcraft internal error: ServerError()\nProcess completed with exit code 1.", nil
}

func TestFailedDetailUsesOnlyFailedJobEvidenceFromObservedAttempt(t *testing.T) {
	gateway := &failedJobGateway{}
	errorsFound := []any{}

	detail := New(gateway, nil).failedDetail(t.Context(), map[string]any{"repo": "snapcrafters/audacity", "id": int64(33958786670), "run_attempt": 2}, Options{FailedLogLines: 40, FailedAnnotationLimit: 10}, "now", &errorsFound)
	if len(errorsFound) != 0 || len(gateway.logs) != 1 || gateway.logs[0] != "snapcrafters/audacity:101288812850" {
		t.Fatalf("requests=%v, errors=%v, want only failed arm64 job", gateway.logs, errorsFound)
	}

	if len(gateway.paths) != 2 || gateway.paths[0] != "repos/snapcrafters/audacity/actions/runs/33958786670/attempts/2/jobs?per_page=100" || !strings.Contains(gateway.paths[1], "check-runs/101288812850/annotations?") {
		t.Fatalf("paths=%v, want observed attempt and failed job annotations", gateway.paths)
	}

	evidence := fmt.Sprint(detail["failed_log_excerpt"])
	if !strings.Contains(evidence, "snapcraft internal error: ServerError()") || strings.Contains(evidence, "97%") || !strings.Contains(evidence, "job 101288812850: Release (arm64)") {
		t.Fatalf("excerpt=%s, want attributed failure without successful-job noise", evidence)
	}

	if jobs := detail["failed_jobs"].([]map[string]any); len(jobs) != 1 || text(jobs[0]["id"]) != "101288812850" {
		t.Fatalf("failed jobs=%v", jobs)
	}

	if logs := detail["failed_job_logs"].([]any); len(logs) != 1 || !strings.Contains(fmt.Sprint(logs[0]), "/job/101288812850") {
		t.Fatalf("job logs=%v, want job source URL", logs)
	}
}

func TestMissingFailedJobLogDoesNotFallBackToSuccessfulJobs(t *testing.T) {
	gateway := &failedJobGateway{logError: errLogsExpired}
	errorsFound := []any{}

	detail := New(gateway, nil).failedDetail(t.Context(), map[string]any{"repo": "snapcrafters/audacity", "id": int64(33958786670), "run_attempt": 2}, Options{FailedLogLines: 40}, "now", &errorsFound)
	if len(errorsFound) != 1 || len(detail["failed_log_excerpt"].([]string)) != 0 || len(gateway.logs) != 1 {
		t.Fatalf("detail=%v, errors=%v, requests=%v", detail, errorsFound, gateway.logs)
	}

	if job := detail["job_evidence"].([]any)[0].(map[string]any); job["complete"] != false {
		t.Fatalf("missing log marked complete: %v", job)
	}
}
