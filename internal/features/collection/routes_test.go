package collection

import (
	"bytes"
	"encoding/json"
	"errors"
	"testing"
	"time"

	"hegel.dev/go/hegel"
)

func drawRouteFile(ht *hegel.T) RouteFile {
	findingID := "finding-" + hegel.Draw(ht, hegel.FromRegex(`[0-9a-f]{32}`, true))
	kind := hegel.Draw(ht, hegel.SampledFrom([]string{"repair", "apply", "classify", "review"}))
	action := map[string]string{"repair": "repair", "apply": "rerun", "classify": "classify", "review": "review"}[kind]

	return RouteFile{
		SchemaVersion: RouteSchemaVersion,
		ScanID:        "scan-" + hegel.Draw(ht, hegel.FromRegex(`[0-9]{1,12}`, true)),
		Routes: []WorkRoute{{
			ID: "work-" + findingID, Kind: kind, Action: action,
			Repository: "snapcrafters/example", FindingID: findingID,
			ObservationRef: "scan:property:batch-0001:snapcrafters/example",
			ObservedAt:     time.Unix(hegel.Draw(ht, hegel.Integers[int64](1_700_000_000, 1_900_000_000)), 0).UTC(),
			AgentRequired:  kind == "classify",
			Validation:     []string{},
		}},
	}
}

func TestRouteFileRoundTrip(t *testing.T) {
	hegel.Test(t, func(ht *hegel.T) {
		file := drawRouteFile(ht)

		data, err := file.Encode()
		if err != nil {
			ht.Fatalf("encode routes: %v", err)
		}

		decoded, err := DecodeRoutes(data)
		if err != nil {
			ht.Fatalf("decode routes: %v", err)
		}

		reencoded, err := decoded.Encode()
		if err != nil {
			ht.Fatalf("re-encode routes: %v", err)
		}

		if !bytes.Equal(data, reencoded) {
			ht.Fatal("route encoding is not deterministic")
		}

		mutation := hegel.Draw(ht, hegel.Integers(0, 2))
		switch mutation {
		case 0:
			decoded.Routes[0].ID = "unstable route ID"
		case 1:
			decoded.Routes[0].ObservedAt = decoded.Routes[0].ObservedAt.Add(time.Nanosecond)
		case 2:
			decoded.Routes[0].AgentRequired = !decoded.Routes[0].AgentRequired
		}

		data, err = json.Marshal(decoded)
		if err != nil {
			ht.Fatalf("marshal route mutation: %v", err)
		}

		if _, err := DecodeRoutes(data); !errors.Is(err, ErrInvalidBatch) {
			ht.Fatalf("route mutation %d was accepted: %v", mutation, err)
		}
	})
}

func TestDiscoveryFailureRoundTripAndMutation(t *testing.T) {
	hegel.Test(t, func(ht *hegel.T) {
		failure := NewDiscoveryFailure(
			"scan-"+hegel.Draw(ht, hegel.FromRegex(`[0-9]{1,12}`, true)),
			DefaultTokenatorRepository,
			DefaultTokenatorPath,
			time.Unix(hegel.Draw(ht, hegel.Integers[int64](1_700_000_000, 1_900_000_000)), 123),
		)

		data, err := failure.Encode()
		if err != nil {
			ht.Fatalf("encode discovery failure: %v", err)
		}

		decoded, err := DecodeDiscoveryFailure(data)
		if err != nil {
			ht.Fatalf("decode discovery failure: %v", err)
		}

		reencoded, err := decoded.Encode()
		if err != nil {
			ht.Fatalf("re-encode discovery failure: %v", err)
		}

		if !bytes.Equal(data, reencoded) || decoded.OccurredAt.Nanosecond() != 0 {
			ht.Fatal("discovery failure encoding or UTC-second normalization changed")
		}

		decoded.Error = "changed: " + hegel.Draw(ht, hegel.Text().MaxSize(80))

		data, err = json.Marshal(decoded)
		if err != nil {
			ht.Fatalf("marshal discovery mutation: %v", err)
		}

		if _, err := DecodeDiscoveryFailure(data); !errors.Is(err, ErrInvalidInventory) {
			ht.Fatalf("untrusted discovery error was accepted: %v", err)
		}
	})
}
