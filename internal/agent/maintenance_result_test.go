package agent

import (
	"encoding/json"
	"errors"
	"strings"
	"testing"

	"github.com/clwsgruk/snapforge/internal/operation"
	"hegel.dev/go/hegel"
)

func TestMaintenanceResultRejectsUnknownFields(t *testing.T) {
	hegel.Test(t, func(ht *hegel.T) {
		input := map[string]any{
			"status":  ResultCompleted,
			"summary": hegel.Draw(ht, hegel.Text().MaxSize(100)),
			"unexpected_" + hegel.Draw(ht, hegel.FromRegex(`[a-z]{1,12}`, true)): true,
		}

		data, err := json.Marshal(input)
		if err != nil {
			ht.Fatalf("marshal result: %v", err)
		}

		if _, err := decodeMaintenanceResult(data); !errors.Is(err, errUnknownResultField) || err.Error() != "result.json contains an unexpected field" {
			ht.Fatalf("expected a public diagnostic omitting the unknown field and value: %v", err)
		}
	}, hegel.WithTestCases(40))
}

func TestMaintenanceResultDoesNotTrustProviderPaths(t *testing.T) {
	hegel.Test(t, func(ht *hegel.T) {
		result := Result{
			Status: ResultCompleted, Summary: hegel.Draw(ht, hegel.Text().MaxSize(80)),
			PatchPath: hegel.Draw(ht, hegel.Text().MaxSize(40)), LogPath: hegel.Draw(ht, hegel.Text().MaxSize(40)),
		}

		data, err := json.Marshal(result)
		if err != nil {
			ht.Fatalf("marshal result: %v", err)
		}

		decoded, err := decodeMaintenanceResult(data)
		if err != nil {
			ht.Fatalf("decode result: %v", err)
		}

		if decoded.PatchPath != "" || decoded.LogPath != "" {
			ht.Fatal("provider nominated a host artifact path")
		}
	}, hegel.WithTestCases(40))
}

func TestUsageRoundTrip(t *testing.T) {
	hegel.Test(t, func(ht *hegel.T) {
		want := Usage{
			Model:        "openrouter/" + hegel.Draw(ht, hegel.FromRegex(`[a-z0-9.-]{1,40}`, true)),
			InputTokens:  hegel.Draw(ht, hegel.Integers[int64](0, 1_000_000_000)),
			OutputTokens: hegel.Draw(ht, hegel.Integers[int64](0, 1_000_000_000)),
		}

		data, err := json.Marshal(want)
		if err != nil {
			ht.Fatalf("marshal usage: %v", err)
		}

		got, err := decodeUsage(data)
		if err != nil {
			ht.Fatalf("decode usage: %v", err)
		}

		if got != want {
			ht.Fatalf("usage = %#v, want %#v", got, want)
		}
	}, hegel.WithTestCases(40))
}

func TestUsageModel(t *testing.T) {
	for _, test := range []struct {
		model   string
		wantErr error
	}{
		{model: ""},
		{model: "provider/model"},
		{model: "  ", wantErr: errInvalidAgentUsage},
		{model: "model\nother", wantErr: errInvalidAgentUsage},
		{model: "model\x00", wantErr: errInvalidAgentUsage},
		{model: "model\rother", wantErr: errInvalidAgentUsage},
	} {
		data, err := json.Marshal(Usage{Model: test.model})
		if err != nil {
			t.Fatalf("marshal usage model: %v", err)
		}

		if _, err := decodeUsage(data); !errors.Is(err, test.wantErr) {
			t.Errorf("decodeUsage(%q) error = %v, want %v", test.model, err, test.wantErr)
		}
	}
}

func TestRepairPromptExamplesDecode(t *testing.T) {
	var statuses []string

	for line := range strings.SplitSeq(repairInstructions, "\n") {
		if !strings.HasPrefix(line, "{") {
			continue
		}

		answer, valid := operation.CheckAnswer(Remediate, []byte(line), nil)
		if !valid {
			t.Fatalf("example violates the repair contract: %s", line)
		}

		r, err := decodeMaintenanceResult(answer)
		if err != nil {
			t.Fatal(err)
		}

		if r.Status == ResultCompleted && (r.IssueSummary == "" || r.HowToTest == "") {
			t.Fatal("missing reviewer guidance")
		}

		statuses = append(statuses, r.Status)
	}

	if strings.Join(statuses, ",") != "no-change,completed" {
		t.Fatalf("missing repair examples: %v", statuses)
	}
}

func TestExplicitNoChangePreservesExplanation(t *testing.T) {
	hegel.Test(t, func(ht *hegel.T) {
		summary := hegel.Draw(ht, hegel.OneOf(hegel.Text(), hegel.SampledFrom([]string{"", "\u200b", "\x00\u200b", "   "})))

		data, err := json.Marshal(map[string]string{"status": ResultNoChange, "summary": summary})
		if err != nil {
			ht.Fatal(err)
		}

		r, err := decodeMaintenanceResult(data)
		if strings.TrimSpace(operation.Diagnostic(summary)) == "" {
			if !errors.Is(err, errNoChangeSummary) {
				ht.Fatalf("accepted unexplained no-change: %v", err)
			}
		} else if err != nil || r.Status != ResultNoChange || r.Summary != summary {
			ht.Fatalf("lost no-change explanation: %+v, %v", r, err)
		}
	})
}

func TestMaintenanceResultRejectsNullValues(t *testing.T) {
	hegel.Test(t, func(ht *hegel.T) {
		text := hegel.Draw(ht, hegel.Text())
		input := map[string]any{"status": "no-change", "summary": "literal null " + text}
		field := hegel.Draw(ht, hegel.SampledFrom([]string{"verification", "evidence"}))
		input[field] = []string{"null", text}

		raw, err := json.Marshal(input)
		if err != nil {
			ht.Fatal(err)
		}

		if _, err := decodeMaintenanceResult(raw); err != nil {
			ht.Fatalf("rejected valid text: %v", err)
		}

		input[field] = nil
		if hegel.Draw(ht, hegel.Booleans()) {
			input[field] = []any{text, nil}
		}

		raw, err = json.Marshal(input)
		if err != nil {
			ht.Fatal(err)
		}

		if _, err := decodeMaintenanceResult(raw); !errors.Is(err, errResultNull) {
			ht.Fatalf("expected null diagnostic, got %v", err)
		}
	})
}
