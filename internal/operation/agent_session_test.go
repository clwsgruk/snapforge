package operation

import (
	"bytes"
	"encoding/json"
	"math"
	"reflect"
	"strings"
	"testing"

	"hegel.dev/go/hegel"
)

func TestPublishedSessionBindsRedactedTextAndCost(t *testing.T) {
	hegel.Test(t, func(ht *hegel.T) {
		n := hegel.Draw(ht, hegel.Integers(0, 100000))
		cost := float64(n) / 100000
		session := AgentSession{Model: "model", Status: "completed", CostUSD: &cost}
		text := hegel.Draw(ht, hegel.Text().Alphabet("abcdef0123456789").MinSize(16).MaxSize(100))
		session.Transcript = SessionText("Assistant: ghp_" + text)

		session.Result = "completed"
		if session.Transcript != "Assistant: [redacted]" {
			ht.Fatal("credential escaped the session redactor")
		}

		data, err := json.Marshal(session)
		if err != nil || !PublicSessionSafe(data) {
			ht.Fatalf("safe session rejected: %v", err)
		}

		for _, unsafe := range [][]byte{
			bytes.Replace(data, []byte("[redacted]"), []byte("ghp_"+text), 1),
			bytes.Replace(data, []byte(`"result":`), []byte(`"result":"private","result":`), 1),
			bytes.Replace(data, []byte(`"model":`), []byte(`"reasoning":"private","model":`), 1),
		} {
			if PublicSessionSafe(unsafe) {
				ht.Fatal("unsafe session accepted")
			}
		}
	})
}

func TestSessionTextBound(t *testing.T) {
	for _, size := range []int{maxSessionTextRunes - 1, maxSessionTextRunes, maxSessionTextRunes + 1} {
		input := strings.Repeat("界", size)
		session := AgentSession{Model: "triage", Status: "completed", Transcript: input}

		data, err := json.Marshal(session)
		if err != nil || PublicSessionSafe(data) != (size <= maxSessionTextRunes) {
			t.Fatalf("unexpected session acceptance for %d runes", size)
		}

		if (SessionText(input) == input) != (size <= maxSessionTextRunes) {
			t.Fatalf("unexpected transcript truncation for %d runes", size)
		}
	}
}

func TestSessionCostRoundTrip(t *testing.T) {
	hegel.Test(t, func(ht *hegel.T) {
		cost := math.Float64frombits(hegel.Draw(ht, hegel.Integers[uint64](0, math.Float64bits(math.MaxFloat64))))
		source := SessionText(hegel.Draw(ht, hegel.Text()))

		record := AgentSession{Model: "model", Status: "completed", Result: source, Transcript: source}
		if hegel.Draw(ht, hegel.Booleans()) {
			record.CostUSD = &cost
		}

		data, err := json.Marshal(record)

		var decoded AgentSession
		if err != nil || !PublicSessionSafe(data) || json.Unmarshal(data, &decoded) != nil || !reflect.DeepEqual(record, decoded) {
			ht.Fatal("session text or cost lost in publication")
		}

		record.CostUSD = new(-1.0 - cost)

		data, err = json.Marshal(record)
		if err != nil || PublicSessionSafe(data) {
			ht.Fatal("negative session cost accepted")
		}
	})
}
