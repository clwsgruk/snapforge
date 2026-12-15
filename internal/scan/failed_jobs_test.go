package scan

import (
	"context"
	"encoding/json"
	"errors"
	"fmt"
	"io"
	"slices"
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

	findings, _, err := extractFindings("snapcrafters/audacity", "scan:release", observed, time.Unix(0, 0))
	if err != nil || len(findings) != 1 || findings[0].Summary != "Step “Build snap” failed. Process exited with code 4." {
		t.Fatalf("published failed step and annotation: findings=%+v err=%v", findings, err)
	}

	if len(gateway.paths) != 2 || gateway.paths[0] != "repos/snapcrafters/audacity/actions/runs/33958786670/attempts/2/jobs?per_page=100" || !strings.Contains(gateway.paths[1], "check-runs/101288812850/annotations?") {
		t.Fatalf("paths=%v, want observed attempt and failed job annotations", gateway.paths)
	}

	jobs := detail["job_evidence"].([]databranch.JobEvidence)
	if len(jobs) != 1 {
		t.Fatalf("failed jobs = %d, want 1", len(jobs))
	}

	job := jobs[0]
	if !job.Complete || job.ID != "101288812850" || job.Name != "Release (arm64)" ||
		job.URL != "https://github.com/snapcrafters/audacity/actions/runs/33958786670/job/101288812850" ||
		!slices.Equal(job.Annotations, []string{"Earlier warning", "Process exited with code 4."}) {
		t.Fatalf("wrong failed job: %+v", job)
	}

	i := slices.Index(job.Lines, "snapcraft internal error: ServerError()")
	if i < 0 || len(job.LineSources) != len(job.Lines) || job.LineSources[i].Line != 1001 {
		t.Fatalf("missing or misattributed log evidence: %v, sources = %v", job.Lines, job.LineSources)
	}
}

func TestMissingFailedJobLogDoesNotFallBackToSuccessfulJobs(t *testing.T) {
	gateway := &failedJobGateway{logError: errLogsExpired}
	errorsFound := []any{}

	detail := New(gateway).failedDetail(t.Context(), map[string]any{"repo": "snapcrafters/audacity", "id": int64(33958786670), "run_attempt": 2}, Options{FailedLogLines: 40}, "now", &errorsFound)
	if len(errorsFound) != 1 || len(gateway.logs) != 1 {
		t.Fatalf("detail=%v, errors=%v, requests=%v", detail, errorsFound, gateway.logs)
	}

	jobs, ok := detail["job_evidence"].([]databranch.JobEvidence)
	if !ok || len(jobs) != 1 {
		t.Fatalf("job evidence has type %T and count %d, want one typed job", detail["job_evidence"], len(jobs))
	}

	if job := jobs[0]; job.Complete || len(job.Lines) != 0 {
		t.Fatalf("missing log marked complete: %v", job)
	}
}
