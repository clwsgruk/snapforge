package classification

import (
	"context"
	"errors"
	"path/filepath"
	"strings"
	"testing"
)

func TestMakeFindingsAndSourceFacts(t *testing.T) {
	observation := map[string]any{"collected_at": "2026-07-29T00:00:00Z", "repository_source": "snapcrafters/tokenator:tokenator.yaml", "tokenator_repositories": []any{"example"}, "failed_runs": []any{map[string]any{"repo": "snapcrafters/example", "id": float64(555), "run_attempt": float64(2), "workflow_id": float64(9), "path": ".github/workflows/update.yaml", "name": "Update", "details": map[string]any{"failed_jobs": []any{map[string]any{"name": "build (amd64)"}}}}}, "testing_issues": []any{}, "open_pull_requests": []any{}, "workflows": []any{map[string]any{"repo": "snapcrafters/example", "id": float64(42), "name": "Update", "path": ".github/workflows/update.yaml", "state": "disabled_inactivity", "html_url": "https://example/workflow"}}, "config_errors": []any{}}
	findings, err := MakeFindings(observation)
	if err != nil {
		t.Fatalf("MakeFindings() failed: %v", err)
	}
	if len(findings) != 2 {
		t.Fatalf("findings=%d", len(findings))
	}
	facts := SourceFacts(findings[0])
	if facts["run_id"] != float64(555) || facts["first_failing_job"] != "build (amd64)" || facts["tokenator_monitored"] != true {
		t.Fatalf("facts=%#v", facts)
	}
	classified := domainClassify(findings[1])
	if classified["recommended_action"] != "enable-workflow" {
		t.Fatalf("classification=%#v", classified)
	}
}

func TestValidateRejectsUnsafeAutomationCombinations(t *testing.T) {
	valid := map[string]any{"repo": "snapcrafters/example", "run_url": "https://example/run", "workflow_role": "update", "root_cause_summary": "transient", "class": "transient-infra", "confidence": "high", "recommended_action": "rerun-failed-jobs", "safe_to_automate": true, "evidence": []any{"concrete transient evidence"}, "needs_human": false}
	if err := Validate(valid); err != nil {
		t.Fatalf("Validate(valid) failed: %v", err)
	}
	valid["confidence"] = "medium"
	if err := Validate(valid); err == nil || !strings.Contains(err.Error(), "high-confidence") {
		t.Fatalf("err=%v", err)
	}
}

func TestRunStopsWhenContextIsAlreadyCancelled(t *testing.T) {
	ctx, cancel := context.WithCancel(t.Context())
	cancel()
	_, err := Run(ctx, Options{StateDir: t.TempDir()})
	if !errors.Is(err, context.Canceled) {
		t.Fatalf("err=%v", err)
	}
}

func TestClassificationPathIsUniqueForNonRunFindings(t *testing.T) {
	out := t.TempDir()
	records := []map[string]any{
		{"repo": "snapcrafters/example", "workflow_role": "testing-issue", "run_url": "https://github.com/snapcrafters/example/issues/1", "source_facts": map[string]any{"issue_number": 1}},
		{"repo": "snapcrafters/example", "workflow_role": "testing-issue", "run_url": "https://github.com/snapcrafters/example/issues/2", "source_facts": map[string]any{"issue_number": 2}},
		{"repo": "snapcrafters/example", "workflow_role": "open-pr-inventory", "run_url": "https://github.com/snapcrafters/example/pull/1", "source_facts": map[string]any{"pr_number": 1}},
		{"repo": "snapcrafters/example", "workflow_role": "open-pr-inventory", "run_url": "https://github.com/snapcrafters/example/pull/2", "source_facts": map[string]any{"pr_number": 2}},
		{"repo": "snapcrafters/tokenator", "workflow_role": "config-error", "source_facts": map[string]any{"config_scope": "parse", "config_message": "first"}},
		{"repo": "snapcrafters/tokenator", "workflow_role": "config-error", "source_facts": map[string]any{"config_scope": "parse", "config_message": "second"}},
	}
	paths := make(map[string]bool, len(records))
	for _, record := range records {
		path, err := classificationPath(record, out)
		if err != nil {
			t.Fatalf("classificationPath() failed: %v", err)
		}
		if filepath.Dir(path) != out {
			t.Fatalf("path escaped output directory: %s", path)
		}
		if paths[path] {
			t.Fatalf("classification path collision: %s", path)
		}
		paths[path] = true
	}
}

func TestTokenatorParseErrorsInvalidateAutomationProvenance(t *testing.T) {
	observation := map[string]any{
		"collected_at":           "2026-09-02T00:00:00Z",
		"repository_source":      "snapcrafters/tokenator:tokenator.yaml",
		"tokenator_repositories": []any{"example"},
		"failed_runs":            []any{map[string]any{"repo": "snapcrafters/example", "id": 1}},
		"config_errors":          []any{map[string]any{"scope": "parse", "message": "invalid entry"}},
	}
	findings, err := MakeFindings(observation)
	if err != nil {
		t.Fatalf("MakeFindings() failed: %v", err)
	}
	for _, finding := range findings {
		if finding["tokenator_monitored"] == true || finding["repository_source"] != "" || finding["inventory_collected_at"] != "" {
			t.Fatalf("parse error must remove write provenance: %#v", finding)
		}
	}
}

func domainClassify(finding map[string]any) map[string]any {
	result := ClassifyDeterministically(finding)
	if result == nil {
		return nil
	}
	return result.Record
}
