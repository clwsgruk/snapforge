package collection

import (
	"context"
	"crypto/sha256"
	"encoding/json"
	"errors"
	"fmt"
	"io"
	"slices"
	"testing"
	"time"

	"github.com/clwsgruk/snapforge/internal/features/triage"
	"github.com/clwsgruk/snapforge/internal/snapshot"
)

var errJobPageUnavailable = errors.New("job page unavailable")

type jobEvidenceGateway struct {
	jobs            []map[string]any
	annotations     []map[string]any
	secondPageError bool
	requests        []string
	logs            []string
}

type historicalGateway struct {
	*inventoryGateway
	log string
}

func (g historicalGateway) JobLog(_ context.Context, repo, jobID string) (string, error) {
	if repo != "snapcrafters/example" || jobID != "10" {
		return "", io.ErrUnexpectedEOF
	}

	return g.log, nil
}

func TestJobEvidencePreservesObservationFingerprint(t *testing.T) {
	// Golden hashes cover the complete fixed-clock redacted batch observation.
	for _, tc := range []struct {
		name        string
		conclusion  string
		annotations []any
		wantDigest  string
	}{
		{name: "logged failure", conclusion: "failure", wantDigest: "42d9fa65d7a77330809c91f7a597c1a897be5b81de79876220f18fc51ff82715"},
		{name: "annotation-only cancellation", conclusion: "cancelled", annotations: []any{map[string]any{"message": "runner unavailable"}}, wantDigest: "1a61b029a033bfd6329c4de13ac915f4822c41980471c09249bd2a95bb6b73ad"},
	} {
		t.Run(tc.name, func(t *testing.T) {
			const workflowPath = ".github/workflows/release-to-candidate.yml"

			run := map[string]any{
				"id": 1, "workflow_id": 1, "run_attempt": 1, "status": "completed",
				"conclusion": tc.conclusion, "path": workflowPath, "name": "Release to Candidate",
				"head_sha": "original", "created_at": "2026-09-18T00:00:00Z",
			}
			gateway := historicalGateway{inventoryGateway: &inventoryGateway{responses: map[string]inventoryResponse{
				"repos/snapcrafters/example": {value: map[string]any{"archived": false}},
				"repos/snapcrafters/example/actions/workflows?per_page=100": {value: map[string]any{"workflows": []any{map[string]any{
					"id": 1, "name": "Release to Candidate", "path": workflowPath, "state": "active",
				}}}},
				"repos/snapcrafters/example/issues?state=open&labels=testing&per_page=100": {value: []any{}},
				"repos/snapcrafters/example/pulls?state=open&per_page=100":                 {value: []any{}},
				"repos/snapcrafters/example/actions/runs?per_page=10":                      {value: map[string]any{"workflow_runs": []any{run}}},
				"repos/snapcrafters/example/actions/workflows/1/runs?per_page=10":          {value: map[string]any{"workflow_runs": []any{run}}},
				"repos/snapcrafters/example/actions/runs/1/attempts/1/jobs?per_page=100": {value: map[string]any{"jobs": []any{map[string]any{
					"id": 10, "conclusion": tc.conclusion, "check_run_url": "https://api.github.com/check-runs/10",
				}}}},
				"repos/snapcrafters/example/check-runs/10/annotations?per_page=20": {value: tc.annotations},
			}}, log: "build failed"}
			service := New(gateway)
			service.now = func() time.Time { return time.Date(2026, time.September, 18, 0, 0, 0, 0, time.UTC) }

			manifest, err := NewManifest(DiscoverRequest{ScanID: "scan-1", FetchedAt: service.now()}, DefaultTokenatorRepository, DefaultTokenatorPath,
				[]byte("org: snapcrafters\nrepos:\n  - name: example\n"))
			if err != nil {
				t.Fatalf("create discovery manifest: %v", err)
			}

			result, err := service.CollectBatch(t.Context(), manifest, "batch-0001", 1,
				Options{FailedLogLines: 80, FailedAnnotationLimit: 20, RunsPerRepository: 10, WorkflowRunsPerWorkflow: 10},
				triage.New(nil, nil))
			if err != nil {
				t.Fatalf("collect fixed observation: %v", err)
			}

			observation := result.Repositories[0].Observation
			fingerprint := observation["material_fingerprint"]

			if fingerprint != tc.wantDigest {
				t.Errorf("material fingerprint = %q, want %q", fingerprint, tc.wantDigest)
			}

			delete(observation, "material_fingerprint")

			encoded, err := json.Marshal(observation)
			if err != nil {
				t.Fatalf("encode fingerprint input: %v", err)
			}

			if got := fmt.Sprintf("%x", sha256.Sum256(encoded)); got != tc.wantDigest {
				t.Errorf("complete observation bytes digest = %s, want %s", got, tc.wantDigest)
			}
		})
	}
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
	detail := New(gateway).failedDetail(t.Context(), map[string]any{"repo": "snapcrafters/example", "id": 1, "run_attempt": 3}, Options{FailedLogLines: 80}, "now", &errorsFound)

	evidence, ok := detail["job_evidence"].([]snapshot.JobEvidence)
	if !ok {
		t.Fatalf("job evidence has type %T, want []snapshot.JobEvidence", detail["job_evidence"])
	}

	if len(evidence) != 1 || len(gateway.logs) != 0 || len(errorsFound) != 0 || detail["evidence_complete"] != true {
		t.Fatalf("detail=%v logs=%v errors=%v", detail, gateway.logs, errorsFound)
	}

	job := evidence[0]
	if job.ID != "1" || !job.Complete || len(job.Annotations) != 1 {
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

			detail := New(gateway).failedDetail(t.Context(), map[string]any{"repo": "snapcrafters/example", "id": 1, "run_attempt": 2}, Options{FailedLogLines: 80}, "now", &errorsFound)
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
	detail := New(gateway).failedDetail(t.Context(), map[string]any{"repo": "snapcrafters/example", "id": 1}, Options{FailedLogLines: 80, FailedAnnotationLimit: 2}, "now", &errorsFound)

	jobs, ok := detail["job_evidence"].([]snapshot.JobEvidence)
	if !ok || len(jobs) != 1 {
		t.Fatalf("job evidence has type %T and count %d, want one typed job", detail["job_evidence"], len(jobs))
	}

	job := jobs[0]
	if job.Complete {
		t.Fatalf("truncated annotations marked complete: %v", job)
	}
}
