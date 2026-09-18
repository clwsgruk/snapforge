package maintenance

import (
	"encoding/json"
	"io"
	"log/slog"
	"path/filepath"
	"strings"
	"testing"
	"time"

	"github.com/clwsgruk/snapforge/internal/execution"
	"github.com/clwsgruk/snapforge/internal/state"
	"github.com/dbos-inc/dbos-transact-golang/dbos"
)

func sourceRemediationWorkflow(_ dbos.Context, _ remediationInput) (bool, error) { return true, nil }

func sourceFindingWorkflow(_ dbos.Context, _ findingInput) (bool, error) { return true, nil }

func TestActionSourceRemainsOnOriginalAttemptAfterFindingAdvances(t *testing.T) {
	store, err := state.New(t.TempDir())
	if err != nil {
		t.Fatalf("open store: %v", err)
	}

	t.Cleanup(func() {
		closeErr := store.Close()
		if closeErr != nil {
			t.Errorf("close store: %v", closeErr)
		}
	})

	engine, err := execution.New(t.Context(), execution.Config{DatabasePath: filepath.Join(t.TempDir(), "workflows.db"), ApplicationVersion: "test"})
	if err != nil {
		t.Fatalf("create engine: %v", err)
	}

	dbos.RegisterWorkflow(engine.Context(), sourceRemediationWorkflow)
	dbos.RegisterWorkflow(engine.Context(), sourceFindingWorkflow)

	launchErr := engine.Launch()
	if launchErr != nil {
		t.Fatalf("launch engine: %v", launchErr)
	}

	t.Cleanup(func() {
		shutdownErr := engine.Shutdown(5 * time.Second)
		if shutdownErr != nil {
			t.Errorf("shutdown engine: %v", shutdownErr)
		}
	})

	observation := map[string]any{"failed_runs": []any{map[string]any{
		"id": int64(33958786670), "run_attempt": 2, "head_sha": "original-sha", "name": "Release", "workflow_kind": "release",
		"html_url": "https://github.com/snapcrafters/audacity/actions/runs/33958786670",
	}}}

	reference, err := store.CreateDocument(t.Context(), "observation", "original", observation)
	if err != nil {
		t.Fatalf("record original observation: %v", err)
	}

	input := extractFindings("snapcrafters/audacity", reference, observation)[0]
	// Existing workflows recorded a generic URL; their immutable observation still
	// contains the exact attempt and must be usable without rewriting any state.
	input.Finding.SourceURL = "https://github.com/snapcrafters/audacity/actions/runs/33958786670"

	remediation, err := dbos.RunWorkflow(engine.Context(), sourceRemediationWorkflow, remediationInput{Finding: input.Finding}, dbos.WithWorkflowID("approval-execution"))
	if err != nil {
		t.Fatalf("record remediation: %v", err)
	}

	_, getResultErr := remediation.GetResult()
	if getResultErr != nil {
		t.Fatalf("complete fixture remediation: %v", getResultErr)
	}

	finding, err := dbos.RunWorkflow(engine.Context(), sourceFindingWorkflow, input, dbos.WithWorkflowID("triage-execution"))
	if err != nil {
		t.Fatalf("record finding workflow: %v", err)
	}

	_, getResultErr2 := finding.GetResult()
	if getResultErr2 != nil {
		t.Fatalf("complete fixture finding: %v", getResultErr2)
	}

	current := input.Finding
	current.ObservationRef = "db://documents/999999"
	current.SourceURL += "/attempts/3"

	upsertFindingErr := store.UpsertFinding(t.Context(), current)
	if upsertFindingErr != nil {
		t.Fatalf("advance finding: %v", upsertFindingErr)
	}

	s := &Service{engine: engine, store: store, logger: slog.New(slog.NewTextHandler(io.Discard, nil))}

	want := input.Finding.SourceURL + "/attempts/2"
	for _, id := range []string{"approval-execution", "triage-execution"} {
		if got := s.ActionSourceURL(id, current.Repository, current.ID); got != want {
			t.Fatalf("source for %s=%q, want %q", id, got, want)
		}
	}

	for _, request := range []struct{ id, repository, finding string }{
		{id: "missing", repository: current.Repository, finding: current.ID},
		{id: "approval-execution", repository: "other/repository", finding: current.ID},
		{id: "approval-execution", repository: current.Repository, finding: "another-finding"},
	} {
		if got := s.ActionSourceURL(request.id, request.repository, request.finding); got != "" {
			t.Fatalf("mismatched source=%q, want no link", got)
		}
	}

	missing, err := dbos.RunWorkflow(engine.Context(), sourceRemediationWorkflow, remediationInput{Finding: current}, dbos.WithWorkflowID("missing-observation"))
	if err != nil {
		t.Fatalf("record missing evidence fixture: %v", err)
	}

	_, getResultErr3 := missing.GetResult()
	if getResultErr3 != nil {
		t.Fatalf("complete missing evidence fixture: %v", getResultErr3)
	}

	if got := s.ActionSourceURL("missing-observation", current.Repository, current.ID); got != "" {
		t.Fatalf("missing observation source=%q, want no guess", got)
	}

	detail, err := engine.Detail("approval-execution")
	if err != nil {
		t.Fatalf("read safe projection: %v", err)
	}

	encoded, err := json.Marshal(detail)
	if err != nil {
		t.Fatalf("encode safe projection: %v", err)
	}

	if strings.Contains(string(encoded), reference) {
		t.Fatal("public projection exposed private workflow input")
	}
}
