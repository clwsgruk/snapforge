package agent

import (
	"encoding/json"
	"strings"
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

func TestOpenCodeProfileUsesOnlyProviderGateway(t *testing.T) {
	hegel.Test(t, func(ht *hegel.T) {
		image := "ghcr.io/clwsgruk/snapforge-agent@sha256:" + hegel.Draw(ht, hegel.FromRegex(`[0-9a-f]{64}`, true))

		profile, err := NewOpenCodeProfile(OpenCodeOptions{
			Image: image, ProviderURL: "http://10.0.0.2:8081/api/v1", Network: "snapforge-repair", ProxyURL: "http://10.0.0.1:3128",
		})
		if err != nil {
			ht.Fatalf("construct OpenCode profile: %v", err)
		}

		if len(profile.Credentials) != 0 || profile.Environment["SNAPFORGE_OPENROUTER_URL"] != "http://10.0.0.2:8081/api/v1" {
			ht.Fatalf("unexpected credentials: %#v", profile.Credentials)
		}

		for key, value := range profile.Environment {
			upper := strings.ToUpper(key)
			if strings.Contains(upper, "TOKEN") || strings.Contains(upper, "SECRET") || strings.Contains(upper, "API_KEY") ||
				strings.Contains(value, "sk-or-") {
				ht.Fatalf("provider secret entered environment %s", key)
			}
		}
	}, hegel.WithTestCases(40))
}

func TestOpenCodeProfileRejectsUnpinnedImages(t *testing.T) {
	hegel.Test(t, func(ht *hegel.T) {
		digest := hegel.Draw(ht, hegel.FromRegex(`[0-9a-f]{1,63}`, true))

		_, err := NewOpenCodeProfile(OpenCodeOptions{Image: "agent@sha256:" + digest})
		if err == nil {
			ht.Fatal("OpenCode profile accepted an incomplete image digest")
		}
	}, hegel.WithTestCases(40))
}
