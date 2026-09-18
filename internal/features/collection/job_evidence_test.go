package collection

import (
	"context"
	"encoding/json"
	"errors"
	"fmt"
	"io"
	"slices"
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

	var value any

	switch path {
	case "repos/snapcrafters/example/actions/runs/1/attempts/1/jobs?per_page=100",
		"repos/snapcrafters/example/actions/runs/1/attempts/2/jobs?per_page=100",
		"repos/snapcrafters/example/actions/runs/1/attempts/3/jobs?per_page=100":
		value = map[string]any{"jobs": g.jobs}
	case "repos/snapcrafters/example/actions/runs/1/attempts/2/jobs?per_page=100&page=2":
		if g.secondPageError {
			return errJobPageUnavailable
		}

		value = map[string]any{"jobs": []map[string]any{{"id": 101, "conclusion": "failure", "check_run_url": "https://api.github.com/check-runs/101"}}}
	case "repos/snapcrafters/example/check-runs/1/annotations?per_page=20",
		"repos/snapcrafters/example/check-runs/1/annotations?per_page=2",
		"repos/snapcrafters/example/check-runs/101/annotations?per_page=20":
		value = g.annotations
	default:
		return fmt.Errorf("%w: unexpected job evidence endpoint %s", io.ErrUnexpectedEOF, path)
	}

	data, err := json.Marshal(value)
	if err != nil {
		return err
	}

	return json.Unmarshal(data, target)
}

func (g *jobEvidenceGateway) JobLog(_ context.Context, repo, id string) (string, error) {
	g.logs = append(g.logs, id)
	if repo != "snapcrafters/example" || (id != "1" && id != "101") {
		return "", io.ErrUnexpectedEOF
	}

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
	for _, test := range []struct {
		name         string
		fail         bool
		wantComplete bool
		wantErrors   int
		wantLogs     []string
	}{
		{name: "failed job on second page", wantComplete: true, wantLogs: []string{"101"}},
		{name: "second page unavailable retains incomplete attempt", fail: true, wantErrors: 1},
	} {
		t.Run(test.name, func(t *testing.T) {
			gateway := &jobEvidenceGateway{secondPageError: test.fail}
			for i := range 100 {
				gateway.jobs = append(gateway.jobs, map[string]any{"id": i + 1, "conclusion": "success"})
			}

			errorsFound := []any{}

			detail := New(gateway, nil).failedDetail(t.Context(), map[string]any{"repo": "snapcrafters/example", "id": 1, "run_attempt": 2}, Options{FailedLogLines: 80}, "now", &errorsFound)
			if detail["evidence_complete"] != test.wantComplete {
				t.Errorf("attempt completeness = %v, want %t", detail["evidence_complete"], test.wantComplete)
			}

			if !slices.Equal(gateway.logs, test.wantLogs) {
				t.Errorf("job log IDs = %v, want %v", gateway.logs, test.wantLogs)
			}

			if len(errorsFound) != test.wantErrors {
				t.Errorf("collector errors = %v, want count %d", errorsFound, test.wantErrors)
			}

			wantPaths := []string{"repos/snapcrafters/example/actions/runs/1/attempts/2/jobs?per_page=100", "repos/snapcrafters/example/actions/runs/1/attempts/2/jobs?per_page=100&page=2"}
			if test.wantComplete {
				wantPaths = append(wantPaths, "repos/snapcrafters/example/check-runs/101/annotations?per_page=20")
			}

			if !slices.Equal(gateway.requests, wantPaths) {
				t.Errorf("requests = %v, want %v", gateway.requests, wantPaths)
			}
		})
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
