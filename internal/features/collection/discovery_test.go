package collection

import (
	"bytes"
	"encoding/json"
	"errors"
	"testing"
	"time"

	"hegel.dev/go/hegel"
)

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
