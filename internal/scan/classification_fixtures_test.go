package scan

import (
	"bytes"
	"encoding/json"
	"io"
	"os"
	"path/filepath"
	"testing"

	"github.com/clwsgruk/snapforge/internal/observation"
	"github.com/clwsgruk/snapforge/internal/triage"
)

type replayExpectation struct {
	Classifier    string                  `json:"classifier"`
	Disposition   observation.Disposition `json:"disposition"`
	Authoritative bool                    `json:"authoritative"`
	Recovery      triage.RecoveryPolicy   `json:"recovery"`
	Constraints   []triage.RecoveryPolicy `json:"constraints"`
	Validators    []string                `json:"validators"`
	Matches       []string                `json:"matches"`
	Excluded      []string                `json:"excluded"`
	AgentCalls    int                     `json:"agent_calls"`
}

type classificationReplay struct {
	Version      int               `json:"version"`
	ID           string            `json:"id"`
	Purpose      string            `json:"purpose"`
	Change       string            `json:"intentional_change,omitempty"`
	WorkflowPath string            `json:"workflow_path,omitempty"`
	LineLimit    int               `json:"line_limit,omitempty"`
	Jobs         []replayJob       `json:"jobs"`
	Expected     replayExpectation `json:"expected"`
}

func loadClassificationReplays(t *testing.T) []classificationReplay {
	t.Helper()

	paths, err := filepath.Glob("../../fixtures/triage/*.json")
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

	if fixture.Expected.Classifier == "" {
		t.Fatalf("replay %s needs a selected classifier", path)
	}

	return fixture
}
