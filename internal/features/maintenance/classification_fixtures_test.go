package maintenance

import (
	"bytes"
	"encoding/json"
	"io"
	"os"
	"path/filepath"
	"testing"

	"github.com/clwsgruk/snapforge/internal/features/triage"
	"github.com/clwsgruk/snapforge/internal/harness"
)

type replayExpectation struct {
	Classifier    string                  `json:"classifier"`
	Disposition   harness.Disposition     `json:"disposition"`
	Authoritative bool                    `json:"authoritative"`
	Recovery      triage.RecoveryPolicy   `json:"recovery"`
	Constraints   []triage.RecoveryPolicy `json:"constraints"`
	Validators    []string                `json:"validators"`
	Matches       []string                `json:"matches"`
	Excluded      []string                `json:"excluded"`
	AgentCalls    int                     `json:"agent_calls"`
	Error         string                  `json:"error,omitempty"`
}

type classificationReplay struct {
	Version      int               `json:"version"`
	ID           string            `json:"id"`
	Purpose      string            `json:"purpose"`
	Change       string            `json:"intentional_change,omitempty"`
	WorkflowPath string            `json:"workflow_path,omitempty"`
	LineLimit    int               `json:"line_limit,omitempty"`
	Legacy       bool              `json:"legacy,omitempty"`
	Jobs         []replayJob       `json:"jobs"`
	Agent        []triage.Signal   `json:"agent,omitempty"`
	Expected     replayExpectation `json:"expected"`
}

func (r classificationReplay) collectionInput() replayCollection {
	return replayCollection{
		Jobs:         r.Jobs,
		WorkflowPath: r.WorkflowPath,
		LineLimit:    r.LineLimit,
	}
}

func loadClassificationReplays(t *testing.T) []classificationReplay {
	t.Helper()

	paths, err := filepath.Glob("../../../fixtures/triage/*.json")
	if err != nil {
		t.Fatalf("discover classification fixtures: %v", err)
	}

	if len(paths) == 0 {
		t.Fatal("no classification replay fixtures found")
	}

	fixtures := make([]classificationReplay, 0, len(paths))
	seen := make(map[string]string)

	for _, path := range paths {
		fixture := readClassificationReplay(t, path)
		if previous, duplicate := seen[fixture.ID]; duplicate {
			t.Fatalf("fixture ID %q appears in both %s and %s", fixture.ID, previous, path)
		}

		seen[fixture.ID] = path
		fixtures = append(fixtures, fixture)
	}

	return fixtures
}

func readClassificationReplay(t *testing.T, path string) classificationReplay {
	t.Helper()

	data, err := os.ReadFile(path)
	if err != nil {
		t.Fatalf("read replay %s: %v", path, err)
	}

	var fixture classificationReplay

	decoder := json.NewDecoder(bytes.NewReader(data))
	decoder.DisallowUnknownFields()

	decodeErr := decoder.Decode(&fixture)
	if decodeErr != nil {
		t.Fatalf("decode replay %s: %v", path, decodeErr)
	}

	decodeErr2 := decoder.Decode(new(any))
	if decodeErr2 != io.EOF {
		t.Fatalf("replay %s must contain exactly one JSON document", path)
	}

	if fixture.Version != 1 {
		t.Fatalf("replay %s has unsupported version %d", path, fixture.Version)
	}

	if fixture.ID == "" || fixture.Purpose == "" || len(fixture.Jobs) == 0 {
		t.Fatalf("replay %s requires an ID, purpose, and at least one job", path)
	}

	if fixture.Expected.Classifier == "" && fixture.Expected.Error == "" {
		t.Fatalf("replay %s needs a selected classifier or expected error", path)
	}

	return fixture
}

func TestClassificationReplaysCoverRegistry(t *testing.T) {
	covered := make(map[string]bool)

	for _, fixture := range loadClassificationReplays(t) {
		for _, id := range fixture.Expected.Matches {
			covered[id] = true
		}
	}

	registered := make(map[string]bool)

	for _, rule := range triage.Registry() {
		if rule.ID() == "" || rule.Family() == "" {
			t.Errorf("rule %T has an empty identity or family", rule)
		}

		if registered[rule.ID()] {
			t.Errorf("duplicate registered rule ID %q", rule.ID())
		}

		registered[rule.ID()] = true
		if !covered[rule.ID()] {
			t.Errorf("registered rule %q has no replay expectation", rule.ID())
		}
	}
}
