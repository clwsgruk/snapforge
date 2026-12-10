package agent

import (
	"bytes"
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

		got := sessionEvents(strings.NewReader(stream), nil, false).cost
		if got == nil || *got != first+second {
			ht.Fatalf("incorrect session cost for %v + %v", first, second)
		}

		for _, extra := range []string{`{"type":"step_finish","part":{"id":"third"}}`, `{"type":"step_start","part":{"messageID":"incomplete"}}`, "incomplete JSON"} {
			got := sessionEvents(strings.NewReader(stream+extra), nil, false).cost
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

	got := sessionEvents(strings.NewReader(stream), nil, true).text
	if got != "Assistant: Inspecting the manifest.\nTool: read completed\nAssistant: Found the package." {
		t.Fatalf("unexpected transcript: %s", got)
	}

	got = sessionEvents(strings.NewReader(stream), []byte("the manifest"), true).text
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

			got := sessionEvents(strings.NewReader(stream), nil, success).text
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

	got := sessionEvents(strings.NewReader(stream), nil, false).text
	if got != "Retry after invalid classifier JSON.\nTool: read completed" {
		t.Fatalf("retry activity: %q", got)
	}
}

func TestToolDetailsSelectOnlyThePublicInput(t *testing.T) {
	hegel.Test(t, func(ht *hegel.T) {
		path := hegel.Draw(ht, hegel.FromRegex(`[a-z0-9]{1,24}/[a-z0-9]{1,24}\.yaml`, true))
		secret := hegel.Draw(ht, hegel.Text().MaxSize(128))

		fetch := "https://name:private@github.com/owner/repo/blob/main/" + path + "?signature=private#private"
		for _, item := range []struct{ tool, field, value, want string }{
			{"shell", "command", "cd /workspace && git status --short", "cd /workspace && git status --short"},
			{"shell", "command", "sed -n '14,28p' " + path, "sed -n '14,28p' " + path},
			{"bash", "command", "cat '" + path + "' | wc -l", "cat " + path + " | wc -l"},
			{"webfetch", "url", fetch, "https://github.com/owner/repo/blob/main/" + path},
			{"shell", "command", "cat \"" + path + "\"", "cat " + path},
			{"webfetch", "url", "https://github.com/password_reset/" + path, "https://github.com"},
			{"edit", "path", path, path},
			{"write", "path", path, path},
			{"read", "filePath", path, path},
			{"grep", "path", path, path},
			{"glob", "path", path, path},
			{"webfetch", "url", "https://hooks.example/private/" + path, "https://hooks.example"},
			{"shell", "command", "curl -H 'X-Private: " + path + "' https://example.org", "curl [arguments withheld]"},
		} {
			state := map[string]any{"status": "completed", "input": map[string]string{item.field: item.value, "content": secret, "description": secret}, "output": secret}

			data, err := json.Marshal(map[string]any{"type": "tool_use", "part": map[string]any{"tool": item.tool, "state": state}})
			if err != nil {
				ht.Fatal(err)
			}

			prefix := "Tool: " + item.tool + " completed"

			got := sessionEvents(bytes.NewReader(data), nil, true).text
			if got != prefix+"\n\t"+item.want {
				ht.Fatalf("public %s: %q", item.tool, got)
			}

			got = sessionEvents(bytes.NewReader(data), []byte(item.value), true).text
			if got != prefix {
				ht.Fatalf("private %s argument escaped: %q", item.tool, got)
			}
		}
	})
}

func TestToolDetailsLeaveRoomForAssistantOutput(t *testing.T) {
	hegel.Test(t, func(ht *hegel.T) {
		count := hegel.Draw(ht, hegel.Integers(55, 100))
		field := strings.Repeat("a", 256)
		event := fmt.Sprintf("{\"type\":\"tool_use\",\"part\":{\"tool\":\"read\",\"state\":{\"status\":\"completed\",\"input\":{\"path\":%q}}}}\n", field)
		final := strings.Repeat("z", 12000)
		stream := strings.Repeat(event, count) + fmt.Sprintf(`{"type":"text","part":{"text":%q}}`, final)

		got := sessionEvents(strings.NewReader(stream), nil, true).text
		if !strings.HasSuffix(got, "\nAssistant: "+final) || strings.Count(got, "Tool: read completed") != count ||
			strings.Count(got, "\n\t"+field) != (8<<10)/(len(field)+2) {
			ht.Fatal("tool summaries displaced assistant output or changed call order")
		}
	})
}

func TestFailedSessionCommitsOnlyEarlierAssistantMessages(t *testing.T) {
	hegel.Test(t, func(ht *hegel.T) {
		word := hegel.Draw(ht, hegel.FromRegex(`[a-z]{1,40}`, true))
		end := hegel.Draw(ht, hegel.SampledFrom([]string{"", "{\"type\":\"snapforge_format_retry\",\"code\":68}\n"}))
		stream := fmt.Sprintf("{\"type\":\"text\",\"part\":{\"messageID\":\"one\",\"text\":%q}}\n", word) +
			"{\"type\":\"text\",\"part\":{\"messageID\":\"two\",\"text\":\"rejected answer\"}}\n" +
			"{\"type\":\"step_start\",\"part\":{\"messageID\":\"three\"}}\n" +
			"{\"type\":\"text\",\"part\":{\"messageID\":\"three\",\"text\":\" \"}}\n" + end
		text := sessionEvents(strings.NewReader(stream), nil, false).text

		want := "Assistant: " + word
		if end != "" {
			want += "\nRetry after invalid classifier JSON."
		}

		if text != want {
			ht.Fatal("bookkeeping changed the boundary between commentary and the rejected answer")
		}
	})
}

func TestOpenCodeEditMetadataBindsOnlyPublicChangesToTheirCall(t *testing.T) {
	hegel.Test(t, func(ht *hegel.T) {
		name := hegel.Draw(ht, hegel.FromRegex(`[a-z]{1,20}\.yaml`, true))
		file := "/workspace/" + name
		hunks := "@@ -1 +1 @@\n-before\n+after\n"
		diff := "Index: " + file + "\n=====\n--- " + file + "\n+++ " + file + "\n" + hunks
		files := map[string]any{"files": []map[string]string{{"file": file, "patch": diff}}}

		nested := hegel.Draw(ht, hegel.Booleans())
		if nested {
			files = map[string]any{"metadata": files, "content": "private output"}
		}

		status := hegel.Draw(ht, hegel.SampledFrom([]string{"completed", "error", "running"}))
		state := map[string]any{"status": status, "input": map[string]string{"path": file, "oldString": "private input"}, "metadata": files}

		event, err := json.Marshal(map[string]any{"type": "tool_use", "part": map[string]any{"tool": "edit", "state": state}})
		if err != nil {
			ht.Fatal(err)
		}

		stream := "{\"type\":\"tool_use\",\"part\":{\"tool\":\"shell\",\"state\":{\"status\":\"completed\",\"input\":{\"command\":\"git status --short\"}}}}\n" + string(event)
		for _, key := range [][]byte{nil, []byte("before")} {
			activity := sessionEvents(strings.NewReader(stream), key, true)

			text, patches := activity.text, activity.patches
			if text != "Tool: shell completed\n\tgit status --short\nTool: edit "+status+"\n\t"+file {
				ht.Fatalf("editing disturbed public call summaries: %q", text)
			}

			if status == "completed" && key == nil {
				if len(patches) != 1 || patches[0].Call != 2 || patches[0].Diff != hunks || patches[0].File != name {
					ht.Fatal("successful edit lost its diff or call identity")
				}
			} else if len(patches) != 0 {
				ht.Fatal("failed or sensitive edit published its contents")
			}
		}
	})
}

func TestDetailedFileArgumentsSurvivePublicationWithoutRawState(t *testing.T) {
	hegel.Test(t, func(ht *hegel.T) {
		path := hegel.Draw(ht, hegel.FromRegex(`[a-z]{1,18}/[a-z]{1,18}`, true))

		offset := hegel.Draw(ht, hegel.Integers(1, 1024))
		for _, tool := range []string{"read", "glob", "grep"} {
			input := map[string]any{"path": path, "pattern": "**/*.yaml", "include": "*.{yaml,yml}", "offset": offset, "limit": 8, "body": "private input"}

			e, err := json.Marshal(map[string]any{"type": "tool_use", "part": map[string]any{"tool": tool, "state": map[string]any{"status": "completed", "input": input, "output": "private output"}}})
			if err != nil {
				ht.Fatal(err)
			}

			want := fmt.Sprintf(`{"path":%q,"pattern":"**/*.yaml"}`, path)
			if tool == "read" {
				want = fmt.Sprintf(`{"path":%q,"offset":%d,"limit":8}`, path, offset)
			}

			if tool == "grep" {
				want = fmt.Sprintf(`{"path":%q,"pattern":"**/*.yaml","include":"*.{yaml,yml}"}`, path)
			}

			got := sessionEvents(bytes.NewReader(e), nil, true).text
			if got != "Tool: "+tool+" completed\n\t"+want {
				ht.Fatalf("%s arguments changed: %s", tool, got)
			}
		}
	})
}
