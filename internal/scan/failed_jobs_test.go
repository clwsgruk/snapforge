package scan

import (
	"context"
	"encoding/json"
	"errors"
	"fmt"
	"io"
	"strings"
	"testing"
	"time"

	"github.com/clwsgruk/snapforge/internal/databranch"
)

var errLogsExpired = errors.New("logs expired")

type failedJobGateway struct {
	paths    []string
	logs     []string
	logError error
}

func (g *failedJobGateway) Get(_ context.Context, path string, target any) error {
	g.paths = append(g.paths, path)
	if path == "repos/snapcrafters/audacity/check-runs/101288812850/annotations?per_page=10" || path == "repos/snapcrafters/audacity/check-runs/101288812850/annotations?per_page=20" {
		return json.Unmarshal([]byte(`[{"annotation_level":"warning","message":"Earlier warning"},{"annotation_level":"failure","message":"Process exited with code 4."}]`), target)
	}

	if path != "repos/snapcrafters/audacity/actions/runs/33958786670/attempts/2/jobs?per_page=100" {
		return fmt.Errorf("%w: unexpected endpoint %s", io.ErrUnexpectedEOF, path)
	}

	decoder := json.NewDecoder(strings.NewReader(`{"jobs":[
		{"id":101288813001,"name":"Release (amd64)","conclusion":"success","check_run_url":"https://api.github.com/repos/snapcrafters/audacity/check-runs/101288813001"},
		{"id":101288812850,"name":"Release (arm64)","conclusion":"failure","steps":[{"name":"Checkout","conclusion":"success"},{"name":"Build snap","conclusion":"failure"}],"html_url":"https://github.com/snapcrafters/audacity/actions/runs/33958786670/job/101288812850","check_run_url":"https://api.github.com/repos/snapcrafters/audacity/check-runs/101288812850"},
		{"id":101293789363,"name":"Call for testing","conclusion":"skipped"}
	]}`))
	decoder.UseNumber()

	return decoder.Decode(target)
}

func (g *failedJobGateway) JobLog(_ context.Context, repository, id string) (string, error) {
	g.logs = append(g.logs, repository+":"+id)
	if repository != "snapcrafters/audacity" || id != "101288812850" {
		return "", fmt.Errorf("%w: unexpected job log %s:%s", io.ErrUnexpectedEOF, repository, id)
	}

	if g.logError != nil {
		return "", g.logError
	}

	return strings.Repeat("Command errors (if any): b''\n", 1000) + "snapcraft internal error: ServerError()\nProcess completed with exit code 1.", nil
}

func TestFailedDetailUsesOnlyFailedJobEvidenceFromObservedAttempt(t *testing.T) {
	gateway := &failedJobGateway{}
	errorsFound := []any{}

	detail := New(gateway).failedDetail(t.Context(), map[string]any{"repo": "snapcrafters/audacity", "id": int64(33958786670), "run_attempt": 2}, Options{FailedLogLines: 40, FailedAnnotationLimit: 10}, "now", &errorsFound)
	if len(errorsFound) != 0 || len(gateway.logs) != 1 || gateway.logs[0] != "snapcrafters/audacity:101288812850" {
		t.Fatalf("requests=%v, errors=%v, want only failed arm64 job", gateway.logs, errorsFound)
	}

	run := map[string]any{"name": "Release", "details": detail}

	observed, err := redactObservation(map[string]any{"failed_runs": []any{run}})
	if err != nil {
		t.Fatal(err)
	}

	findings, err := ExtractFindings("snapcrafters/audacity", "scan:release", observed, time.Unix(0, 0))
	if err != nil || len(findings) != 1 || findings[0].Summary != "Step “Build snap” failed. Process exited with code 4." {
		t.Fatalf("published failed step and annotation: findings=%+v err=%v", findings, err)
	}

	if len(gateway.paths) != 2 || gateway.paths[0] != "repos/snapcrafters/audacity/actions/runs/33958786670/attempts/2/jobs?per_page=100" || !strings.Contains(gateway.paths[1], "check-runs/101288812850/annotations?") {
		t.Fatalf("paths=%v, want observed attempt and failed job annotations", gateway.paths)
	}

	excerpt, ok := detail["failed_log_excerpt"].([]string)
	if !ok {
		t.Fatalf("failed log excerpt has type %T, want []string", detail["failed_log_excerpt"])
	}

	evidence := strings.Join(excerpt, "\n")
	if !strings.Contains(evidence, "snapcraft internal error: ServerError()") || strings.Contains(evidence, "97%") || !strings.Contains(evidence, "job 101288812850: Release (arm64)") {
		t.Fatalf("excerpt=%s, want attributed failure without successful-job noise", evidence)
	}

	if jobs := detail["failed_jobs"].([]map[string]any); len(jobs) != 1 || text(jobs[0]["id"]) != "101288812850" {
		t.Fatalf("failed jobs=%v", jobs)
	}

	logs, ok := detail["failed_job_logs"].([]any)
	if !ok {
		t.Fatalf("job logs have type %T, want []any", detail["failed_job_logs"])
	}

	if len(logs) != 1 {
		t.Fatalf("job log count = %d, want 1", len(logs))
	}

	log, ok := logs[0].(map[string]any)
	if !ok {
		t.Fatalf("job log has type %T, want map[string]any", logs[0])
	}

	if log["job_id"] != "101288812850" {
		t.Errorf("job log ID = %v, want failed job", log["job_id"])
	}

	if log["url"] != "https://github.com/snapcrafters/audacity/actions/runs/33958786670/job/101288812850" {
		t.Errorf("job log URL = %v", log["url"])
	}
}

func TestMissingFailedJobLogDoesNotFallBackToSuccessfulJobs(t *testing.T) {
	gateway := &failedJobGateway{logError: errLogsExpired}
	errorsFound := []any{}

	detail := New(gateway).failedDetail(t.Context(), map[string]any{"repo": "snapcrafters/audacity", "id": int64(33958786670), "run_attempt": 2}, Options{FailedLogLines: 40}, "now", &errorsFound)
	if len(errorsFound) != 1 || len(detail["failed_log_excerpt"].([]string)) != 0 || len(gateway.logs) != 1 {
		t.Fatalf("detail=%v, errors=%v, requests=%v", detail, errorsFound, gateway.logs)
	}

	jobs, ok := detail["job_evidence"].([]databranch.JobEvidence)
	if !ok || len(jobs) != 1 {
		t.Fatalf("job evidence has type %T and count %d, want one typed job", detail["job_evidence"], len(jobs))
	}

	if job := jobs[0]; job.Complete {
		t.Fatalf("missing log marked complete: %v", job)
	}
}
