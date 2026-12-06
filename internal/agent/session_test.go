package agent

import (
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
