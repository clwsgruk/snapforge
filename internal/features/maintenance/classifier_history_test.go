package maintenance

import (
	"context"
	"encoding/json"
	"errors"
	"fmt"
	"strings"
	"testing"
	"time"

	"github.com/clwsgruk/snapforge/internal/classifierstats"
	"github.com/clwsgruk/snapforge/internal/features/collection"
	"github.com/clwsgruk/snapforge/internal/features/triage"
)

var errUnexpectedHistoryRequest = errors.New("unexpected history request")

var errExpiredLog = errors.New("log has expired")

// The embedded nil Gateway makes any accidental mutation call fail the test.
type historyGateway struct {
	Gateway
	reads       []string
	logReads    int
	unavailable bool
}

func (g *historyGateway) Get(_ context.Context, path string, target any) error {
	g.reads = append(g.reads, path)
	endpoint, _, _ := strings.Cut(path, "?")

	var value any

	switch endpoint {
	case "repos/snapcrafters/example/actions/runs":
		value = map[string]any{"workflow_runs": []any{map[string]any{
			"id": 1, "run_attempt": 2, "status": "completed", "conclusion": "success",
			"head_sha": "original", "path": ".github/workflows/build.yml",
		}}}
	case "repos/snapcrafters/example/actions/runs/1/attempts/1":
		value = map[string]any{
			"id": 1, "run_attempt": 1, "status": "completed", "conclusion": "failure",
			"head_sha": "original", "updated_at": "2026-09-18T00:00:00Z",
			"path": ".github/workflows/build.yml",
		}
	case "repos/snapcrafters/example/actions/runs/1/attempts/1/jobs":
		value = map[string]any{"jobs": []any{map[string]any{
			"id": "123", "conclusion": "failure", "name": "Build",
			"completed_at":  "2026-09-17T23:59:00Z",
			"check_run_url": "https://api.github.com/repos/snapcrafters/example/check-runs/123",
		}}}
	case "repos/snapcrafters/example/check-runs/123/annotations":
		value = []any{map[string]string{"message": "The job has exceeded the maximum execution time of 6h0m0s."}}
	default:
		return fmt.Errorf("%w: %s", errUnexpectedHistoryRequest, path)
	}

	payload, err := json.Marshal(value)
	if err != nil {
		return err
	}

	return json.Unmarshal(payload, target)
}

func (g *historyGateway) JobLog(context.Context, string, string) (string, error) {
	g.logReads++
	if g.unavailable {
		return "", errExpiredLog
	}

	return "Error: The operation was canceled.\nThe job has exceeded the maximum execution time of 360 minutes.", nil
}

func TestHistoryCollectsFailedAttemptOfSuccessfulRunWithoutAgentsOrActions(t *testing.T) {
	store := newReplayStore(t)
	gateway := &historyGateway{}
	service := &Service{
		store:     store,
		gateway:   gateway,
		collector: collection.New(gateway, store),
	}
	service.config.Store(&Config{
		AnalyticsHistoryDays: 7,
		Collection: collection.Options{
			FailedLogLines:        80,
			FailedAnnotationLimit: 20,
		},
	})

	input := historyInput{Repository: "snapcrafters/example", Until: time.Date(2026, 9, 18, 12, 0, 0, 0, time.UTC)}
	for range 2 {
		collectClassifierHistoryErr := service.collectClassifierHistory(t.Context(), input)
		if collectClassifierHistoryErr != nil {
			t.Fatalf("collect historical attempts: %v", collectClassifierHistoryErr)
		}
	}

	if gateway.logReads != 1 {
		t.Fatalf("historical attempt was not deduplicated: %d log reads", gateway.logReads)
	}

	complete, err := store.HasClassifierAttempt(t.Context(), input.Repository, 1, 1, triage.PolicyRevision)
	if err != nil || !complete {
		t.Fatalf("failed attempt was not checkpointed: complete=%t, error=%v", complete, err)
	}

	coverage, err := store.ClassifierCoverage(t.Context())
	if err != nil || len(coverage) != 1 || coverage[0].Status != "current" {
		t.Fatalf("history coverage: %+v, %v", coverage, err)
	}
}

func TestHistoryGapDoesNotAdvanceWatermarkAndCanRecover(t *testing.T) {
	store := newReplayStore(t)
	gateway := &historyGateway{unavailable: true}
	service := &Service{store: store, gateway: gateway, collector: collection.New(gateway, store)}
	service.config.Store(&Config{
		AnalyticsHistoryDays: 7,
		Collection:           collection.Options{FailedLogLines: 80, FailedAnnotationLimit: 20},
	})

	input := historyInput{Repository: "snapcrafters/example", Until: time.Date(2026, 9, 18, 12, 0, 0, 0, time.UTC)}

	collectClassifierHistoryErr := service.collectClassifierHistory(t.Context(), input)
	if collectClassifierHistoryErr == nil {
		t.Fatal("expired log should be a visible ingestion failure")
	}

	coverage, err := store.ClassifierCoverage(t.Context())
	if err != nil {
		t.Fatalf("read gap coverage: %v", err)
	}

	if len(coverage) != 1 {
		t.Fatalf("gap coverage count = %d, want 1", len(coverage))
	}

	if coverage[0].Status != "partial" || coverage[0].Through != "" {
		t.Fatalf("gap advanced the history watermark: %+v, %v", coverage, err)
	}

	gateway.unavailable = false

	collectClassifierHistoryErr2 := service.collectClassifierHistory(t.Context(), input)
	if collectClassifierHistoryErr2 != nil {
		t.Fatalf("retry historical gap: %v", collectClassifierHistoryErr2)
	}

	watermark, err := store.ClassifierWatermark(t.Context())
	if err != nil {
		t.Fatalf("read recovered history watermark: %v", err)
	}

	overview, err := store.ClassifierOverview(t.Context(), classifierstats.Query{
		From: "2026-09-17T00:00:00Z", To: "2026-09-19T00:00:00Z",
		AsOf: watermark, Origin: "historical-replay", Limit: 25,
	})
	if err != nil || overview.Health.FailedEvaluations != 1 {
		t.Fatalf("historical failure audit was lost: %+v, %v", overview, err)
	}
}
