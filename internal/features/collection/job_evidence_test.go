package collection

import (
	"context"
	"encoding/json"
	"errors"
	"strings"
	"testing"
)

var errJobPageUnavailable = errors.New("job page unavailable")

type jobEvidenceGateway struct {
	jobs            []map[string]any
	annotations     []map[string]any
	secondPageError bool
	requests        []string
	logs            []string
}

func (g *jobEvidenceGateway) Get(_ context.Context, path string, target any) error {
	g.requests = append(g.requests, path)

	var value any = map[string]any{"jobs": g.jobs}
	if strings.Contains(path, "&page=2") {
		if g.secondPageError {
			return errJobPageUnavailable
		}

		value = map[string]any{"jobs": []map[string]any{{"id": 101, "conclusion": "failure", "check_run_url": "https://api.github.com/check-runs/101"}}}
	}

	if strings.Contains(path, "/annotations?") {
		value = g.annotations
	}

	data, err := json.Marshal(value)
	if err != nil {
		return err
	}

	return json.Unmarshal(data, target)
}

func (g *jobEvidenceGateway) JobLog(_ context.Context, _, id string) (string, error) {
	g.logs = append(g.logs, id)

	return "snapcraft internal error: ServerError()", nil
}

func TestCancelledPlatformAnnotationIsCollectedWithoutJobLog(t *testing.T) {
	gateway := &jobEvidenceGateway{jobs: []map[string]any{
		{"id": 1, "name": "unacquired runner", "conclusion": "cancelled", "check_run_url": "https://api.github.com/check-runs/1"},
		{"id": 2, "conclusion": "success"},
	}, annotations: []map[string]any{{"message": "The job was not acquired by Runner of type hosted even after multiple attempts"}}}
	errorsFound := []any{}
	detail := New(gateway, nil).failedDetail(t.Context(), map[string]any{"repo": "snapcrafters/example", "id": 1, "run_attempt": 3}, Options{FailedLogLines: 80}, "now", &errorsFound)

	evidence := detail["job_evidence"].([]any)
	if len(evidence) != 1 || len(gateway.logs) != 0 || len(errorsFound) != 0 || detail["evidence_complete"] != true {
		t.Fatalf("detail=%v logs=%v errors=%v", detail, gateway.logs, errorsFound)
	}

	job := evidence[0].(map[string]any)
	if job["id"] != "1" || job["complete"] != true || len(job["annotations"].([]string)) != 1 {
		t.Fatalf("job evidence=%v", job)
	}
}

func TestAttemptJobPaginationCompleteness(t *testing.T) {
	for _, fail := range []bool{false, true} {
		gateway := &jobEvidenceGateway{secondPageError: fail}
		for i := range 100 {
			gateway.jobs = append(gateway.jobs, map[string]any{"id": i + 1, "conclusion": "success"})
		}

		errorsFound := []any{}

		detail := New(gateway, nil).failedDetail(t.Context(), map[string]any{"repo": "snapcrafters/example", "id": 1, "run_attempt": 2}, Options{FailedLogLines: 80}, "now", &errorsFound)
		if detail["evidence_complete"] != !fail {
			t.Fatalf("fail=%t detail=%v errors=%v", fail, detail, errorsFound)
		}

		if !fail && (len(gateway.logs) != 1 || gateway.logs[0] != "101") {
			t.Fatalf("failed job beyond first page not collected: %v", gateway.logs)
		}
	}
}

func TestAnnotationTruncationAndMissingLogMarkJobIncomplete(t *testing.T) {
	gateway := &jobEvidenceGateway{jobs: []map[string]any{{"id": 1, "conclusion": "failure", "check_run_url": "https://api.github.com/check-runs/1"}}, annotations: []map[string]any{{"message": "error one"}, {"message": "error two"}}}
	errorsFound := []any{}
	detail := New(gateway, nil).failedDetail(t.Context(), map[string]any{"repo": "snapcrafters/example", "id": 1}, Options{FailedLogLines: 80, FailedAnnotationLimit: 2}, "now", &errorsFound)

	job := detail["job_evidence"].([]any)[0].(map[string]any)
	if job["complete"] != false {
		t.Fatalf("truncated annotations marked complete: %v", job)
	}
}
