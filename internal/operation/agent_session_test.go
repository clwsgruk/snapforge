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

func TestToolSummaryWithholdsCredentialsInsideOperands(t *testing.T) {
	hegel.Test(t, func(ht *hegel.T) {
		token := "ghp_" + hegel.Draw(ht, hegel.Text().Alphabet("abcdef0123456789").MinSize(16).MaxSize(64))

		path := "/tmp/build_" + token
		for _, item := range []struct{ tool, value, want string }{
			{"read", path, ""},
			{"shell", "cat '" + path + "'", "cat [arguments withheld]"},
			{"webfetch", "https://github.com/org/repo/blob/main" + path, "https://github.com"},
		} {
			if got := ToolSummary(item.tool, item.value); got != item.want {
				ht.Fatalf("credential escaped via %s: %q", item.tool, got)
			}
		}
	})
}

func TestPublisherChecksToolDetailsAtTheirOwnBoundary(t *testing.T) {
	hegel.Test(t, func(ht *hegel.T) {
		size := hegel.Draw(ht, hegel.Integers(1, 513))
		count := hegel.Draw(ht, hegel.Integers(1, 24))
		detail := strings.Repeat("a", size)
		call := "Tool: read completed\n\t" + detail
		record := AgentSession{
			Model: "model", Status: "completed", TranscriptFormat: IndentedTranscript,
			Transcript: strings.TrimSuffix(strings.Repeat(call+"\n", count), "\n"),
		}

		encoded, err := json.Marshal(record)
		if err != nil {
			ht.Fatal(err)
		}

		if PublicSessionSafe(encoded) != (size <= 512 && count*(size+2) <= 8192) {
			ht.Fatal("publisher accepted the wrong detail size or total")
		}

		for _, invalid := range []string{call + "\n\tsecond", "Tool: shell completed\n\tcurl -d private", "Tool: webfetch completed\n\thttps://name:password@example.com/private?sig=secret"} {
			record.Transcript = invalid

			data, err := json.Marshal(record)
			if err != nil || PublicSessionSafe(data) {
				ht.Fatal("publisher accepted unchecked tool payload")
			}
		}
	})
}
