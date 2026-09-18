package maintenance

import (
	"context"
	"encoding/json"
	"errors"
	"fmt"
	"strings"
	"testing"

	"github.com/clwsgruk/snapforge/internal/features/collection"
	"github.com/clwsgruk/snapforge/internal/state"
)

var (
	errUnexpectedReplayRequest     = errors.New("unexpected replay request")
	errAnnotationsUnavailable      = errors.New("annotations unavailable")
	errUnexpectedAnnotationRequest = errors.New("unexpected annotation request")
	errLogUnavailable              = errors.New("log unavailable")
	errUnexpectedReplayJob         = errors.New("unexpected replay job")
)

type replayJob struct {
	ID                     string   `json:"id"`
	Name                   string   `json:"name,omitempty"`
	Conclusion             string   `json:"conclusion"`
	Log                    string   `json:"log,omitempty"`
	Annotations            []string `json:"annotations,omitempty"`
	LogUnavailable         bool     `json:"log_unavailable,omitempty"`
	AnnotationsUnavailable bool     `json:"annotations_unavailable,omitempty"`
}

type replayCollection struct {
	Jobs         []replayJob
	WorkflowPath string
	LineLimit    int
}

type replayGateway struct {
	jobs []replayJob
	path string
}

func (g replayGateway) Get(_ context.Context, path string, target any) error {
	endpoint, _, _ := strings.Cut(path, "?")

	value, err := g.response(endpoint)
	if err != nil {
		return err
	}

	payload, err := json.Marshal(value)
	if err != nil {
		return fmt.Errorf("encode replay response for %s: %w", endpoint, err)
	}

	return json.Unmarshal(payload, target)
}

func (g replayGateway) response(endpoint string) (any, error) {
	const repository = "repos/snapcrafters/example"

	if strings.HasPrefix(endpoint, repository+"/check-runs/") {
		return g.annotations(endpoint)
	}

	switch endpoint {
	case repository:
		return map[string]bool{
			"archived": false,
			"disabled": false,
		}, nil

	case repository + "/issues", repository + "/pulls":
		return []any{}, nil

	case repository + "/actions/runs", repository + "/actions/workflows/1/runs":
		run := map[string]any{
			"id":          1,
			"workflow_id": 1,
			"run_attempt": 1,
			"head_sha":    "original",
			"status":      "completed",
			"conclusion":  "failure",
			"event":       "push",
			"name":        "Release to Candidate",
			"path":        g.path,
			"created_at":  "2026-09-18T00:00:00Z",
		}

		return map[string]any{"workflow_runs": []any{run}}, nil

	case repository + "/actions/workflows":
		workflow := map[string]any{
			"id":    1,
			"name":  "Release to Candidate",
			"path":  g.path,
			"state": "active",
		}

		return map[string]any{"workflows": []any{workflow}}, nil

	case repository + "/actions/runs/1/attempts/1/jobs":
		jobs := make([]map[string]any, 0, len(g.jobs))

		for _, job := range g.jobs {
			jobs = append(jobs, map[string]any{
				"id":            job.ID,
				"name":          job.Name,
				"conclusion":    job.Conclusion,
				"check_run_url": "https://api.github.com/" + repository + "/check-runs/" + job.ID,
			})
		}

		return map[string]any{"jobs": jobs}, nil

	default:
		return nil, fmt.Errorf("%w %s", errUnexpectedReplayRequest, endpoint)
	}
}

func (g replayGateway) annotations(endpoint string) ([]map[string]string, error) {
	for _, job := range g.jobs {
		if !strings.HasSuffix(endpoint, "/check-runs/"+job.ID+"/annotations") {
			continue
		}

		if job.AnnotationsUnavailable {
			return nil, errAnnotationsUnavailable
		}

		items := make([]map[string]string, 0, len(job.Annotations))

		for _, annotation := range job.Annotations {
			items = append(items, map[string]string{"message": annotation})
		}

		return items, nil
	}

	return nil, fmt.Errorf("%w %s", errUnexpectedAnnotationRequest, endpoint)
}

func (g replayGateway) JobLog(_ context.Context, _, id string) (string, error) {
	for _, job := range g.jobs {
		if job.ID != id {
			continue
		}

		if job.LogUnavailable {
			return "", errLogUnavailable
		}

		return job.Log, nil
	}

	return "", fmt.Errorf("%w %s", errUnexpectedReplayJob, id)
}

func collectReplayObservation(t *testing.T, store *state.Store, input replayCollection) findingInput {
	t.Helper()

	if input.WorkflowPath == "" {
		input.WorkflowPath = ".github/workflows/release-to-candidate.yml"
	}

	if input.LineLimit == 0 {
		input.LineLimit = 80
	}

	options := collection.Options{
		FailedLogLines:          input.LineLimit,
		FailedAnnotationLimit:   20,
		RunsPerRepository:       10,
		WorkflowRunsPerWorkflow: 10,
	}
	gateway := replayGateway{
		jobs: input.Jobs,
		path: input.WorkflowPath,
	}
	collector := collection.New(gateway, store)

	reference, err := collector.CollectRepository(t.Context(), options, "snapcrafters/example")
	if err != nil {
		t.Fatalf("collect replay: %v", err)
	}

	observation := map[string]any{}

	readDocumentErr := store.ReadDocument(t.Context(), reference, &observation)
	if readDocumentErr != nil {
		t.Fatalf("reload observation: %v", readDocumentErr)
	}

	findings := extractFindings("snapcrafters/example", reference, observation)
	if len(findings) != 1 {
		t.Fatalf("collected %d findings, want one; observation=%+v", len(findings), observation)
	}

	return findings[0]
}
