package collection

import (
	"context"
	"encoding/json"
	"fmt"
	"math"
	"slices"
	"testing"

	"github.com/clwsgruk/snapforge/internal/snapshot"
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

func TestFailedDetailRequiresExactNumericJobIdentity(t *testing.T) {
	for _, tc := range []struct {
		name   string
		id     any
		wantID string
		valid  bool
	}{
		{name: "trusted large int64", id: int64(9007199254740993), wantID: "9007199254740993", valid: true},
		{name: "trusted large uint64", id: uint64(9007199254740993), wantID: "9007199254740993", valid: true},
		{name: "number large", id: json.Number("9007199254740993"), wantID: "9007199254740993", valid: true},
		{name: "number maximum", id: json.Number("9223372036854775807"), wantID: "9223372036854775807", valid: true},
		{name: "trusted int", id: int(12), wantID: "12", valid: true},
		{name: "trusted int8", id: int8(12), wantID: "12", valid: true},
		{name: "trusted int16", id: int16(12), wantID: "12", valid: true},
		{name: "trusted int32", id: int32(12), wantID: "12", valid: true},
		{name: "trusted uint", id: uint(12), wantID: "12", valid: true},
		{name: "trusted uint8", id: uint8(12), wantID: "12", valid: true},
		{name: "trusted uint16", id: uint16(12), wantID: "12", valid: true},
		{name: "trusted uint32", id: uint32(12), wantID: "12", valid: true},
		{name: "safe float64 boundary", id: float64(9007199254740991), wantID: "9007199254740991", valid: true},
		{name: "ambiguous float64 boundary", id: float64(9007199254740992)},
		{name: "rounded float64", id: float64(9007199254740993)},
		{name: "fractional float64", id: 1.5},
		{name: "zero float64", id: float64(0)},
		{name: "negative float64", id: float64(-1)},
		{name: "float64 NaN", id: math.NaN()},
		{name: "float64 infinity", id: math.Inf(1)},
		{name: "safe float32 boundary", id: float32(16777215), wantID: "16777215", valid: true},
		{name: "ambiguous float32 boundary", id: float32(16777216)},
		{name: "rounded float32", id: float32(16777217)},
		{name: "fractional float32", id: float32(1.5)},
		{name: "zero float32", id: float32(0)},
		{name: "negative float32", id: float32(-1)},
		{name: "float32 NaN", id: float32(math.NaN())},
		{name: "float32 infinity", id: float32(math.Inf(1))},
		{name: "number exponent", id: json.Number("1e3")},
		{name: "number decimal", id: json.Number("1.0")},
		{name: "number opaque overflow", id: json.Number("1e400")},
		{name: "number integer overflow", id: json.Number("9223372036854775808")},
		{name: "number integer underflow", id: json.Number("-9223372036854775809")},
		{name: "unsigned overflow", id: uint64(math.MaxInt64) + 1},
		{name: "trusted zero", id: int64(0)},
		{name: "trusted negative", id: int64(-1)},
		{name: "number zero", id: json.Number("0")},
		{name: "number negative", id: json.Number("-1")},
		{name: "opaque historical sentinel", id: "job-missing", wantID: "job-missing", valid: true},
		{name: "opaque historical exponent string", id: "1e400", wantID: "1e400", valid: true},
		{name: "opaque historical out of range string", id: "9223372036854775808", wantID: "9223372036854775808", valid: true},
		{name: "opaque historical whitespace", id: " 001 ", wantID: " 001 ", valid: true},
	} {
		t.Run(tc.name, func(t *testing.T) {
			gateway := &numericJobGateway{jobs: []map[string]any{{
				"id": tc.id, "conclusion": "failure", "check_run_url": "https://api.github.com/check-runs/1",
			}}}
			errorsFound := []any{}
			detail := New(gateway, nil).failedDetail(t.Context(), map[string]any{"repo": "snapcrafters/example", "id": 1, "run_attempt": 2}, Options{FailedLogLines: 80}, "now", &errorsFound)

			jobs, ok := detail["job_evidence"].([]snapshot.JobEvidence)
			if !ok {
				t.Fatalf("evidence type = %T, want typed jobs", detail["job_evidence"])
			}

			wantRequests := []string{"repos/snapcrafters/example/actions/runs/1/attempts/2/jobs?per_page=100"}

			if !tc.valid {
				if len(jobs) != 0 || detail["evidence_complete"] != false || len(errorsFound) != 1 {
					t.Errorf("invalid identity retained evidence or completeness: detail=%v errors=%v", detail, errorsFound)
				}

				if len(gateway.logs) != 0 || !slices.Equal(gateway.requests, wantRequests) {
					t.Errorf("invalid identity dispatched diagnostics: requests=%v logs=%v", gateway.requests, gateway.logs)
				}

				return
			}

			if len(jobs) != 1 {
				t.Fatalf("valid job evidence count = %d, want 1", len(jobs))
			}

			if jobs[0].ID != tc.wantID || !jobs[0].Complete || detail["evidence_complete"] != true || len(errorsFound) != 0 {
				t.Errorf("valid identity changed: evidence=%v complete=%v errors=%v", jobs, detail["evidence_complete"], errorsFound)
			}

			wantRequests = append(wantRequests, "repos/snapcrafters/example/check-runs/1/annotations?per_page=20")
			if !slices.Equal(gateway.logs, []string{tc.wantID}) || !slices.Equal(gateway.requests, wantRequests) {
				t.Errorf("valid diagnostics changed: requests=%v logs=%v", gateway.requests, gateway.logs)
			}
		})
	}
}

func TestFailedDetailPreservesValidJobOrderAroundInvalidIdentities(t *testing.T) {
	gateway := &numericJobGateway{jobs: []map[string]any{
		{"id": json.Number("9007199254740993"), "conclusion": "failure", "check_run_url": "https://api.github.com/check-runs/1"},
		{"id": json.Number("1e3"), "conclusion": "failure", "check_run_url": "https://api.github.com/check-runs/2"},
		{"id": json.Number("1e400"), "conclusion": "cancelled", "check_run_url": "https://api.github.com/check-runs/3"},
		{"id": "cancelled-sibling", "conclusion": "cancelled", "check_run_url": "https://api.github.com/check-runs/4"},
		{"id": "job-missing", "conclusion": "failure", "check_run_url": "https://api.github.com/check-runs/5"},
	}}
	errorsFound := []any{}
	detail := New(gateway, nil).failedDetail(t.Context(), map[string]any{"repo": "snapcrafters/example", "id": 1, "run_attempt": 2}, Options{FailedLogLines: 80}, "now", &errorsFound)

	jobs, ok := detail["job_evidence"].([]snapshot.JobEvidence)
	if !ok || len(jobs) != 2 {
		t.Fatalf("evidence shape = %T count %d, want two valid jobs", detail["job_evidence"], len(jobs))
	}

	if jobs[0].ID != "9007199254740993" || jobs[1].ID != "job-missing" || !jobs[0].Complete || !jobs[1].Complete {
		t.Errorf("valid ordered evidence changed: %v", jobs)
	}

	if detail["evidence_complete"] != false || len(errorsFound) != 1 {
		t.Fatalf("omitted identities must leave incomplete detail and one bounded diagnostic: complete=%v errors=%v", detail["evidence_complete"], errorsFound)
	}

	diagnostic, ok := errorsFound[0].(map[string]any)
	if !ok {
		t.Fatalf("diagnostic type = %T, want structured collector error", errorsFound[0])
	}

	if diagnostic["message"] != "omitted 2 jobs with invalid numeric identities for attempt 2" || diagnostic["scope"] != "snapcrafters/example run 1" || diagnostic["collected_at"] != "now" {
		t.Errorf("diagnostic must report exact omitted count and original attempt: %v", diagnostic)
	}

	wantRequests := []string{
		"repos/snapcrafters/example/actions/runs/1/attempts/2/jobs?per_page=100",
		"repos/snapcrafters/example/check-runs/1/annotations?per_page=20",
		"repos/snapcrafters/example/check-runs/4/annotations?per_page=20",
		"repos/snapcrafters/example/check-runs/5/annotations?per_page=20",
	}
	if !slices.Equal(gateway.requests, wantRequests) || !slices.Equal(gateway.logs, []string{"9007199254740993", "job-missing"}) {
		t.Errorf("valid order/cancelled sibling policy changed: requests=%v logs=%v", gateway.requests, gateway.logs)
	}
}
