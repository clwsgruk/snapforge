package agent

import (
	"encoding/json"
	"fmt"
	"strings"
	"testing"

	"hegel.dev/go/hegel"
)

func TestSessionCostCountsDistinctReportedSteps(t *testing.T) {
	hegel.Test(t, func(ht *hegel.T) {
		// Dyadic fractions keep the independently calculated total exact.
		first := float64(hegel.Draw(ht, hegel.Integers(0, 256))) / 256
		second := float64(hegel.Draw(ht, hegel.Integers(0, 256))) / 256
		step := func(id string, cost float64) string {
			return fmt.Sprintf("{\"type\":\"step_finish\",\"part\":{\"id\":%q,\"cost\":%g}}\n", id, cost)
		}
		stream := step("first", first) + step("second", second) + step("first", first)

		_, got := sessionEvents(strings.NewReader(stream), nil, false)
		if got == nil || *got != first+second {
			ht.Fatalf("incorrect session cost for %v + %v", first, second)
		}

		for _, extra := range []string{`{"type":"step_finish","part":{"id":"third"}}`, `{"type":"step_start","part":{"messageID":"incomplete"}}`, "incomplete JSON"} {
			_, got := sessionEvents(strings.NewReader(stream+extra), nil, false)
			if got != nil {
				ht.Fatal("partial stream reported a total")
			}
		}
	})
}

func TestSessionTranscriptRendersOnlyPublicMessages(t *testing.T) {
	stream := `{"type":"text","part":{"messageID":"m","text":"Inspecting the "}}
{"type":"text","part":{"messageID":"m","text":"manifest."}}
{"type":"reasoning","part":{"text":"private reasoning"}}
{"type":"tool_use","part":{"tool":"read","state":{"status":"completed","output":"private content"}}}
{"type":"text","part":{"messageID":"n","text":"Found the package."}}`

	got, _ := sessionEvents(strings.NewReader(stream), nil, true)
	if got != "Assistant: Inspecting the manifest.\nTool: read completed\nAssistant: Found the package." {
		t.Fatalf("unexpected transcript: %s", got)
	}

	got, _ = sessionEvents(strings.NewReader(stream), []byte("the manifest"), true)
	if got != "[content withheld]" {
		t.Fatal("credential split across event chunks was published")
	}
}

// An assistant can quote the transcript itself. A chunk boundary, including
// one immediately before a quoted label, must not introduce a new role.
func TestSessionMultilineCommentaryAcrossChunks(t *testing.T) {
	hegel.Test(t, func(ht *hegel.T) {
		label := hegel.Draw(ht, hegel.SampledFrom([]string{"Assistant: ", "Tool: ", "Retry after ", "[remaining events unavailable]", "\t", ""}))
		word := hegel.Draw(ht, hegel.FromRegex(`[[:alpha:]λ界]{0,32}`, true))
		message := "Inspect\n" + label + word + "\n  end"
		runes := []rune(message)
		split := hegel.Draw(ht, hegel.Integers(0, len(runes)))
		textEvent := func(part, text string) string {
			encoded, err := json.Marshal(map[string]any{"type": "text", "part": map[string]string{"id": part, "messageID": "same", "text": text}})
			if err != nil {
				ht.Fatal(err)
			}

			return string(encoded) + "\n"
		}
		stream := textEvent("first", string(runes[:split])) + textEvent("first", string(runes[split:])) +
			textEvent("second", "Checking.") + `{"type":"tool_use","part":{"tool":"read","state":{"status":"completed","output":"private-canary"}}}` + "\n" +
			textEvent("last", "terminal-canary")

		expected := "Assistant: Inspect\n\t" + label + word + "\n\t  end\nAssistant: Checking.\nTool: read completed"
		for _, success := range []bool{false, true} {
			want := expected
			if success {
				want += "\nAssistant: terminal-canary"
			}

			got, _ := sessionEvents(strings.NewReader(stream), nil, success)
			if got != want {
				ht.Fatalf("session order: got %q, want %q", got, want)
			}
		}
	})
}

func TestRetryMarkerClosesRejectedAnswer(t *testing.T) {
	const stream = `{"type":"text","part":{"text":"unusable classifier answer"}}
{"type":"snapforge_format_retry","code":68}
{"type":"tool_use","part":{"tool":"read","state":{"status":"completed"}}}`

	got, _ := sessionEvents(strings.NewReader(stream), nil, false)
	if got != "Retry after invalid classifier JSON.\nTool: read completed" {
		t.Fatalf("retry activity: %q", got)
	}
}
