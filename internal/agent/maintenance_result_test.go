package agent

import (
	"encoding/json"
	"errors"
	"testing"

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

		if _, err := decodeMaintenanceResult(data); err == nil {
			ht.Fatal("maintenance result accepted an unknown field")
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
