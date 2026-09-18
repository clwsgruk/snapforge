package collection

import (
	"context"
	"errors"
	"io"
	"testing"

	"github.com/clwsgruk/snapforge/internal/snapshot"
)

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

func TestCollectAttemptEvidenceCompleteness(t *testing.T) {
	for _, test := range []struct {
		name        string
		cancelled   bool
		checkURL    string
		annotations []any
		log         string
		jobsErr     error
		wantErr     error
		wantJobs    int
	}{
		{name: "complete", checkURL: "https://api.github.com/check-runs/10", log: "build failed", wantJobs: 1},
		{name: "missing check URL", log: "build failed", wantErr: errIncompleteHistoricalEvidence, wantJobs: 1},
		{name: "empty log", checkURL: "https://api.github.com/check-runs/10", wantErr: errIncompleteHistoricalEvidence, wantJobs: 1},
		{name: "truncated annotations", checkURL: "https://api.github.com/check-runs/10", log: "build failed", annotations: []any{map[string]any{"message": "one"}, map[string]any{"message": "two"}}, wantErr: errIncompleteHistoricalEvidence, wantJobs: 1},
		{name: "job enumeration failure", jobsErr: io.ErrUnexpectedEOF, wantErr: errIncompleteHistoricalEvidence},
		{name: "cancelled platform annotation", cancelled: true, checkURL: "https://api.github.com/check-runs/10", annotations: []any{map[string]any{"message": "runner unavailable"}}, wantJobs: 1},
		{name: "cancelled missing check URL", cancelled: true, wantErr: errIncompleteHistoricalEvidence, wantJobs: 1},
	} {
		t.Run(test.name, func(t *testing.T) {
			conclusion := "failure"
			if test.cancelled {
				conclusion = "cancelled"
			}

			gateway := historicalGateway{inventoryGateway: &inventoryGateway{responses: map[string]inventoryResponse{
				"repos/snapcrafters/example/actions/runs/123/attempts/2/jobs?per_page=100": {value: map[string]any{"jobs": []any{map[string]any{"id": 10, "conclusion": conclusion, "check_run_url": test.checkURL}}}, err: test.jobsErr},
				"repos/snapcrafters/example/check-runs/10/annotations?per_page=2":          {value: test.annotations},
			}}, log: test.log}

			details, err := New(gateway, nil).CollectAttemptEvidence(t.Context(), map[string]any{"repo": "snapcrafters/example", "id": 123, "run_attempt": 2}, Options{FailedLogLines: 80, FailedAnnotationLimit: 2})
			if !errors.Is(err, test.wantErr) {
				t.Fatalf("CollectAttemptEvidence() error = %v, want %v", err, test.wantErr)
			}

			if details == nil {
				t.Fatal("partial details were discarded")
			}

			if details["run_id"] != 123 || details["attempt"] != "2" {
				t.Errorf("historical identity = %v", details)
			}

			jobs, ok := details["job_evidence"].([]snapshot.JobEvidence)
			if !ok {
				t.Fatalf("job evidence has type %T, want []snapshot.JobEvidence", details["job_evidence"])
			}

			if len(jobs) != test.wantJobs {
				t.Fatalf("returned job count = %d, want %d", len(jobs), test.wantJobs)
			}

			if len(jobs) > 0 && jobs[0].Complete != (test.wantErr == nil) {
				t.Errorf("job completeness = %v", jobs[0])
			}
		})
	}
}
