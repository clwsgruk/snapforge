package scan

import (
	"context"
	"encoding/json"
	"fmt"
	"math"
	"slices"
	"strconv"
	"testing"

	"github.com/clwsgruk/snapforge/internal/databranch"
	"hegel.dev/go/hegel"
)

type numericJobGateway struct {
	jobs        []map[string]any
	annotations []map[string]any
	requests    []string
	logs        []string
}

func (n *numericJobGateway) Get(_ context.Context, path string, target any) error {
	n.requests = append(n.requests, path)
	if response, ok := target.(*struct {
		Jobs []map[string]any `json:"jobs"`
	}); ok {
		// Keep raw Number/float/trusted integer metadata intact at this consumer
		// boundary; encoding this fake through float64 would hide the defect.
		response.Jobs = n.jobs

		return nil
	}

	if annotations, ok := target.(*[]map[string]any); ok {
		*annotations = n.annotations

		return nil
	}

	return fmt.Errorf("%w: numeric job target %T", errJobPageUnavailable, target)
}

func (n *numericJobGateway) JobLog(_ context.Context, _, id string) (string, error) {
	n.logs = append(n.logs, id)

	return "build failed", nil
}

func TestActionsIDRequiresAnExactPositiveInteger(t *testing.T) {
	hegel.Test(t, func(ht *hegel.T) {
		number := hegel.Draw(ht, hegel.Integers[int64](1, math.MaxInt64))
		decimal := strconv.FormatInt(number, 10)

		for _, value := range []any{json.Number(decimal), number} {
			if got, ok := actionsID(value); !ok || got != decimal {
				ht.Fatalf("actionsID(%T %v) = (%q, %t), want %s", value, value, got, ok, decimal)
			}
		}

		invalid := hegel.Draw(ht, hegel.SampledFrom([]any{
			json.Number("-" + decimal), json.Number("0" + decimal), json.Number("+" + decimal),
			json.Number(decimal + ".0"), json.Number(decimal + "e0"),
			json.Number("9223372036854775808"), json.Number("0"),
			decimal, "job-missing", float32(1), float64(1), int(0), int64(-1), nil,
			map[string]any{"id": number},
		}))
		if id, ok := actionsID(invalid); ok || id != "" {
			ht.Fatalf("actionsID(%T %v) accepted an invalid coordinate %q", invalid, invalid, id)
		}
	})
}

func TestFailedDetailRefusesToGuessRunCoordinates(t *testing.T) {
	for _, tc := range []struct {
		name string
		run  map[string]any
	}{
		{name: "missing attempt", run: map[string]any{"repo": "snapcrafters/example", "id": 1}},
		{name: "invalid attempt", run: map[string]any{"repo": "snapcrafters/example", "id": 1, "run_attempt": json.Number("0")}},
		{name: "invalid run ID", run: map[string]any{"repo": "snapcrafters/example", "id": "1", "run_attempt": 2}},
	} {
		t.Run(tc.name, func(t *testing.T) {
			gateway := &numericJobGateway{}
			errorsFound := []any{}
			detail := New(gateway).failedDetail(t.Context(), tc.run, Options{}, "now", &errorsFound)

			if len(gateway.requests) != 0 || len(gateway.logs) != 0 {
				t.Fatalf("incomplete attempt contacted GitHub: requests=%v logs=%v", gateway.requests, gateway.logs)
			}

			if detail["evidence_complete"] != false || detail["attempt_url"] != "" || len(errorsFound) != 1 {
				t.Fatalf("incomplete attempt detail = %v, errors = %v", detail, errorsFound)
			}
		})
	}
}

func TestFailedDetailPreservesValidJobOrderAroundInvalidIdentities(t *testing.T) {
	gateway := &numericJobGateway{jobs: []map[string]any{
		{"id": json.Number("9007199254740993"), "conclusion": "failure", "check_run_url": "https://api.github.com/check-runs/1"},
		{"id": json.Number("1e3"), "conclusion": "failure", "check_run_url": "https://api.github.com/check-runs/2"},
		{"id": json.Number("1e400"), "conclusion": "cancelled", "check_run_url": "https://api.github.com/check-runs/3"},
		{"id": 4, "conclusion": "cancelled", "check_run_url": "https://api.github.com/check-runs/4"},
		{"id": "job-missing", "conclusion": "failure", "check_run_url": "https://api.github.com/check-runs/5"},
		{"id": float64(6), "conclusion": "failure", "check_run_url": "https://api.github.com/check-runs/6"},
		{"id": int64(7), "conclusion": "failure", "check_run_url": "https://api.github.com/check-runs/7"},
	}}
	errorsFound := []any{}
	detail := New(gateway).failedDetail(t.Context(), map[string]any{"repo": "snapcrafters/example", "id": 1, "run_attempt": 2}, Options{FailedLogLines: 80}, "now", &errorsFound)

	jobs, ok := detail["job_evidence"].([]databranch.JobEvidence)
	if !ok || len(jobs) != 2 {
		t.Fatalf("evidence shape = %T count %d, want two valid jobs", detail["job_evidence"], len(jobs))
	}

	if jobs[0].ID != "9007199254740993" || jobs[1].ID != "7" || !jobs[0].Complete || !jobs[1].Complete {
		t.Errorf("valid ordered evidence changed: %v", jobs)
	}

	if detail["evidence_complete"] != false || len(errorsFound) != 1 {
		t.Fatalf("omitted identities must leave incomplete detail and one bounded diagnostic: complete=%v errors=%v", detail["evidence_complete"], errorsFound)
	}

	diagnostic, ok := errorsFound[0].(map[string]any)
	if !ok {
		t.Fatalf("diagnostic type = %T, want structured collector error", errorsFound[0])
	}

	if diagnostic["message"] != "omitted 4 jobs with invalid numeric identities for attempt 2" || diagnostic["scope"] != "snapcrafters/example run 1" || diagnostic["collected_at"] != "now" {
		t.Errorf("diagnostic must report exact omitted count and original attempt: %v", diagnostic)
	}

	wantRequests := []string{
		"repos/snapcrafters/example/actions/runs/1/attempts/2/jobs?per_page=100",
		"repos/snapcrafters/example/check-runs/1/annotations?per_page=20",
		"repos/snapcrafters/example/check-runs/4/annotations?per_page=20",
		"repos/snapcrafters/example/check-runs/7/annotations?per_page=20",
	}
	if !slices.Equal(gateway.requests, wantRequests) || !slices.Equal(gateway.logs, []string{"9007199254740993", "7"}) {
		t.Errorf("valid order/cancelled sibling policy changed: requests=%v logs=%v", gateway.requests, gateway.logs)
	}
}
