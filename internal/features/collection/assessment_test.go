package collection

import (
	"context"
	"encoding/json"
	"fmt"
	"io"
	"testing"
	"time"

	"github.com/clwsgruk/snapforge/internal/features/triage"
	"github.com/clwsgruk/snapforge/internal/observation"
)

type assessedBatchGateway struct{}

func (assessedBatchGateway) Get(_ context.Context, path string, target any) error {
	const repository = "snapcrafters/example"

	responses := map[string]any{
		"repos/" + repository: map[string]any{},
		"repos/" + repository + "/actions/workflows?per_page=100": map[string]any{"workflows": []any{map[string]any{
			"id": 7, "name": "Release", "path": ".github/workflows/release-to-candidate.yml", "state": "active",
		}}},
		"repos/" + repository + "/issues?state=open&labels=testing&per_page=100": []any{},
		"repos/" + repository + "/pulls?state=open&per_page=100":                 []any{},
	}
	run := map[string]any{
		"id": 99, "workflow_id": 7, "name": "Release", "path": ".github/workflows/release-to-candidate.yml",
		"status": "completed", "conclusion": "failure", "run_attempt": 1,
		"created_at": "2026-11-30T11:00:00Z", "updated_at": "2026-11-30T11:05:00Z",
		"head_sha": "0123456789012345678901234567890123456789",
	}
	responses["repos/"+repository+"/actions/runs?per_page=20"] = map[string]any{"workflow_runs": []any{run}}
	responses["repos/"+repository+"/actions/workflows/7/runs?per_page=10"] = map[string]any{"workflow_runs": []any{run}}
	responses["repos/"+repository+"/actions/runs/99/attempts/1/jobs?per_page=100"] = map[string]any{"jobs": []any{map[string]any{
		"id": 9, "name": "build", "conclusion": "failure", "completed_at": "2026-11-30T11:05:00Z",
		"html_url":      "https://github.com/snapcrafters/example/actions/runs/99/job/9",
		"check_run_url": "https://api.github.com/repos/snapcrafters/example/check-runs/9",
	}}}
	responses["repos/"+repository+"/check-runs/9/annotations?per_page=20"] = []any{}

	response, ok := responses[path]
	if !ok {
		return fmt.Errorf("%w: GitHub path %s", io.ErrUnexpectedEOF, path)
	}

	data, err := json.Marshal(response)
	if err != nil {
		return err
	}

	return json.Unmarshal(data, target)
}

func (assessedBatchGateway) JobLog(_ context.Context, repository, jobID string) (string, error) {
	if repository != "snapcrafters/example" || jobID != "9" {
		return "", fmt.Errorf("%w: job log %s %s", io.ErrUnexpectedEOF, repository, jobID)
	}

	return "Cloning into 'snapcraft-example'...\nfatal: early EOF\nfatal: fetch-pack: invalid index-pack output", nil
}

func TestCollectBatchRunsDeterministicClassification(t *testing.T) {
	manifest, err := NewManifest(DiscoverRequest{ScanID: "scan-classified", FetchedAt: time.Now()},
		"snapcrafters/tokenator", "tokenator.yaml", []byte("org: snapcrafters\nrepos:\n  - name: example\n"))
	if err != nil {
		t.Fatalf("build manifest: %v", err)
	}

	service := New(assessedBatchGateway{})
	service.now = func() time.Time { return time.Date(2026, 11, 30, 12, 0, 0, 0, time.UTC) }

	result, err := service.CollectBatch(t.Context(), manifest, "batch-0001", 1, Options{}, triage.New(triage.Registry(), nil))
	if err != nil {
		t.Fatalf("collect assessed batch: %v", err)
	}

	repository := result.Repositories[0]
	if !result.Complete() || len(repository.Findings) != 1 || len(repository.Assessments) != 1 {
		t.Fatalf("unexpected assessed repository: %#v", repository)
	}

	assessment := repository.Assessments[0]
	if assessment.Classification.ClassifierID != "git-fetch-eof" || !assessment.Classification.Authoritative ||
		assessment.Classification.Disposition != observation.Transient || assessment.AgentRequired {
		t.Fatalf("unexpected deterministic assessment: %#v", assessment)
	}

	data, err := result.Encode()
	if err != nil {
		t.Fatalf("encode assessed batch: %v", err)
	}

	if _, err := DecodeBatchResult(data); err != nil {
		t.Fatalf("decode assessed batch: %v", err)
	}
}
