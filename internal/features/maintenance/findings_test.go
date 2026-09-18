package maintenance

import (
	"encoding/json"
	"testing"
)

func TestExtractFindingsPreservesLargeJSONRunID(t *testing.T) {
	var observation map[string]any

	data := []byte(`{"failed_runs":[{"id":32958248855,"run_attempt":14,"head_sha":"3108a8d15f59691725ae89ced71e315301ada544","name":"test","html_url":"https://github.com/snapcrafters/example/actions/runs/32958248855"}]}`)

	unmarshalErr := json.Unmarshal(data, &observation)
	if unmarshalErr != nil {
		t.Fatalf("json.Unmarshal() failed: %v", unmarshalErr)
	}

	findings := extractFindings("snapcrafters/example", "db://documents/1", observation)
	if len(findings) != 1 {
		t.Fatalf("extractFindings() returned %d findings, want 1", len(findings))
	}

	if findings[0].RunID != 32958248855 {
		t.Fatalf("extractFindings() run ID = %d, want 32958248855", findings[0].RunID)
	}

	if findings[0].Finding.SourceURL != "https://github.com/snapcrafters/example/actions/runs/32958248855/attempts/14" {
		t.Fatalf("source URL=%q, want observed attempt 14", findings[0].Finding.SourceURL)
	}
}

func TestHydrateRunCoordinatesLoadsFindingObservation(t *testing.T) {
	observation := map[string]any{"failed_runs": []any{map[string]any{
		"id": float64(32958248855), "run_attempt": float64(14), "head_sha": "abc", "name": "test",
		"html_url": "https://github.com/snapcrafters/example/actions/runs/32958248855",
	}}}
	input := extractFindings("snapcrafters/example", "db://documents/1", observation)[0]
	input.RunID = 0

	repaired, err := hydrateRunCoordinates(input, observation)
	if err != nil {
		t.Fatalf("hydrateRunCoordinates() failed: %v", err)
	}

	if repaired.RunID != 32958248855 || repaired.RunAttempt != 14 || repaired.HeadSHA != "abc" {
		t.Fatalf("hydrateRunCoordinates() = run %d attempt %d SHA %q, want run 32958248855 attempt 14 SHA abc",
			repaired.RunID, repaired.RunAttempt, repaired.HeadSHA)
	}
}
