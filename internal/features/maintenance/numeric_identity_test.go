package maintenance

import (
	"encoding/json"
	"errors"
	"math"
	"strconv"
	"testing"
)

func TestInteger64IdentityPrecision(t *testing.T) {
	for _, tc := range []struct {
		name  string
		value any
		want  int64
	}{
		{name: "trusted large integer", value: int64(9007199254740993), want: 9007199254740993},
		{name: "trusted large unsigned", value: uint64(9007199254740993), want: 9007199254740993},
		{name: "number large integer", value: json.Number("9007199254740993"), want: 9007199254740993},
		{name: "trimmed large string", value: " 9007199254740993 ", want: 9007199254740993},
		{name: "number maximum", value: json.Number("9223372036854775807"), want: math.MaxInt64},
		{name: "number minimum", value: json.Number("-9223372036854775808"), want: math.MinInt64},
		{name: "trusted unsigned maximum", value: uint64(math.MaxInt64), want: math.MaxInt64},
		{name: "unsigned overflow", value: uint64(math.MaxInt64) + 1, want: 0},
		{name: "safe positive float boundary", value: float64(9007199254740991), want: 9007199254740991},
		{name: "safe negative float boundary", value: float64(-9007199254740991), want: -9007199254740991},
		{name: "ordinary float", value: float64(32958248855), want: 32958248855},
		{name: "ambiguous positive float boundary", value: float64(9007199254740992), want: 0},
		{name: "ambiguous negative float boundary", value: float64(-9007199254740992), want: 0},
		{name: "rounded large float", value: float64(9007199254740993), want: 0},
		{name: "larger integral float", value: float64(9007199254740994), want: 0},
		{name: "fractional float", value: 1.5, want: 0},
		{name: "not a number", value: math.NaN(), want: 0},
		{name: "positive infinity", value: math.Inf(1), want: 0},
		{name: "negative infinity", value: math.Inf(-1), want: 0},
		{name: "number overflow", value: json.Number("9223372036854775808"), want: 0},
		{name: "number underflow", value: json.Number("-9223372036854775809"), want: 0},
		{name: "string overflow", value: "9223372036854775808", want: 0},
		{name: "string underflow", value: "-9223372036854775809", want: 0},
		{name: "number decimal", value: json.Number("1.0"), want: 0},
		{name: "number exponent", value: json.Number("1e3"), want: 0},
		{name: "number opaque overflow", value: json.Number("1e400"), want: 0},
		{name: "string decimal", value: "1.0", want: 0},
		{name: "string exponent", value: "1e3", want: 0},
		{name: "string nonnumber", value: "not-an-id", want: 0},
	} {
		t.Run(tc.name, func(t *testing.T) {
			if got := integer64(tc.value); got != tc.want {
				t.Errorf("integer64(%v) = %d, want %d", tc.value, got, tc.want)
			}
		})
	}
}

func TestIntegerIdentityDestinationRange(t *testing.T) {
	for _, tc := range []struct {
		name   string
		value  int64
		want32 int
	}{
		{name: "positive 32-bit boundary", value: math.MaxInt32, want32: math.MaxInt32},
		{name: "negative 32-bit boundary", value: math.MinInt32, want32: math.MinInt32},
		{name: "positive 32-bit overflow", value: math.MaxInt32 + 1, want32: 0},
		{name: "negative 32-bit overflow", value: math.MinInt32 - 1, want32: 0},
	} {
		t.Run(tc.name, func(t *testing.T) {
			want := int(tc.value)
			if strconv.IntSize == 32 {
				want = tc.want32
			}

			if got := integer(tc.value); got != want {
				t.Errorf("integer(%d) = %d, want %d on %d-bit destination", tc.value, got, want, strconv.IntSize)
			}
		})
	}
}

func TestFindingCoordinatesRequireExactPositiveIdentity(t *testing.T) {
	for _, tc := range []struct {
		name        string
		id          any
		wantRunID   int64
		wantURL     string
		wantMissing bool
	}{
		{name: "trusted exact large integer", id: int64(9007199254740993), wantRunID: 9007199254740993, wantURL: "https://github.com/example/repo/actions/runs/9007199254740993/attempts/2"},
		{name: "exact large number", id: json.Number("9007199254740993"), wantRunID: 9007199254740993, wantURL: "https://github.com/example/repo/actions/runs/9007199254740993/attempts/2"},
		{name: "exact large string", id: "9007199254740993", wantRunID: 9007199254740993, wantURL: "https://github.com/example/repo/actions/runs/9007199254740993/attempts/2"},
		{name: "ambiguous float", id: float64(9007199254740993), wantMissing: true},
		{name: "out of range number", id: json.Number("9223372036854775808"), wantMissing: true},
		{name: "out of range string", id: "9223372036854775808", wantMissing: true},
		{name: "nonpositive trusted identity", id: int64(-1), wantRunID: -1, wantMissing: true},
	} {
		t.Run(tc.name, func(t *testing.T) {
			observation := map[string]any{"failed_runs": []any{map[string]any{
				"id": tc.id, "run_attempt": json.Number("2"), "head_sha": "original", "workflow_kind": "test", "name": "test",
			}}}

			findings := extractFindings("example/repo", "db://documents/1", observation)
			if len(findings) != 1 {
				t.Fatalf("findings = %d, want 1", len(findings))
			}

			input := findings[0]
			if input.RunID != tc.wantRunID || input.RunAttempt != 2 || input.HeadSHA != "original" {
				t.Errorf("extracted coordinates = run %d attempt %d SHA %q, want run %d attempt 2 SHA original", input.RunID, input.RunAttempt, input.HeadSHA, tc.wantRunID)
			}

			if input.Finding.SourceURL != tc.wantURL {
				t.Errorf("source URL = %q, want %q", input.Finding.SourceURL, tc.wantURL)
			}
			// Force recovery from the finding's immutable observation, as legacy
			// action inputs do, rather than trusting the extracted coordinates.
			input.RunID = 0

			hydrated, err := hydrateRunCoordinates(input, observation)
			if tc.wantMissing {
				if !errors.Is(err, errMissingRerunCoordinates) {
					t.Fatalf("hydrate error = %v, want missing rerun coordinates", err)
				}

				if hydrated.RunID != 0 {
					t.Errorf("rejected hydration returned run ID %d", hydrated.RunID)
				}

				return
			}

			if err != nil {
				t.Fatalf("hydrate: %v", err)
			}

			if hydrated.RunID != tc.wantRunID || hydrated.RunAttempt != 2 || hydrated.HeadSHA != "original" {
				t.Errorf("hydrated coordinates = run %d attempt %d SHA %q, want exact observed run %d attempt 2 SHA original", hydrated.RunID, hydrated.RunAttempt, hydrated.HeadSHA, tc.wantRunID)
			}
		})
	}
}
