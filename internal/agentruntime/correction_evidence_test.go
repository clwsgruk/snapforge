package agentruntime

import (
	"bytes"
	"encoding/json"
	"io"
	"os"
	"path/filepath"
	"slices"
	"strings"
	"testing"
	"testing/iotest"

	"github.com/clwsgruk/snapforge/internal/operation"
	"hegel.dev/go/hegel"
)

func correctionFixtureRead(tool, status, pathKey, path, output string) string {
	data, err := json.Marshal(map[string]any{
		"type": "tool_use", "part": map[string]any{"tool": tool, "state": map[string]any{
			"status": status, "input": map[string]string{pathKey: path}, "output": output,
		}},
	})
	if err != nil {
		panic(err)
	}

	return string(data) + "\n"
}

func TestCorrectionReadRetainsUnicodeExcerpts(t *testing.T) {
	hegel.Test(t, func(ht *hegel.T) {
		source := hegel.Draw(ht, hegel.Text().MinSize(1).MaxSize(20))
		size := hegel.Draw(ht, hegel.SampledFrom([]int{1, 2047, 2048, 2049, 3000}))
		pathSize := hegel.Draw(ht, hegel.SampledFrom([]int{1, 511, 512, 513}))
		path := strings.Repeat("界", pathSize)
		output := string([]rune(strings.Repeat(source, size))[:size])
		pathKey := hegel.Draw(ht, hegel.SampledFrom([]string{"path", "filePath"}))

		event := asJSONObject([]byte(correctionFixtureRead("read", "completed", pathKey, path, output)))

		got, ok := correctionRead(event, "synthetic-provider-key")
		if pathSize > 512 || strings.Contains(output, "synthetic-provider-key") {
			if ok {
				ht.Fatal("private or oversized read accepted")
			}

			return
		}

		want := correctionObservation{Path: path, Excerpt: string([]rune(output)[:min(2048, size)])}
		if !ok || got != want {
			ht.Fatal("completed read lost its path or bounded Unicode excerpt")
		}
	}, hegel.WithTestCases(1000))
}

func TestCorrectionLimitsEvidenceToCompletedWorkspaceReads(t *testing.T) {
	const key = "synthetic-provider-key"

	var transcript strings.Builder
	transcript.WriteString(`{"type":"text","part":{"text":"sensitive rejected answer"}}` + "\n")
	transcript.WriteString("invalid json\n")

	for _, input := range []struct{ tool, state, path, output string }{
		{"read", "completed", "/etc/hosts", "outside"},
		{"read", "completed", "/workspace-other/file", "outside"},
		{"read", "completed", "/workspace/.git/config", "history"},
		{"read", "completed", "foo/../outside", "traversal"},
		{"read", "completed", "/workspace/" + key, "path contains secret"},
		{"read", "completed", "source", strings.Repeat("x", 2050) + key},
		{"read", "running", "source", "unfinished"},
		{"bash", "completed", "source", "shell output"},
	} {
		transcript.WriteString(correctionFixtureRead(input.tool, input.state, "filePath", input.path, input.output))
	}

	var want []correctionObservation

	for file := range strings.FieldsSeq("one two three four five six seven eight nine") {
		transcript.WriteString(correctionFixtureRead("read", "completed", "path", file, "source"))
		want = append(want, correctionObservation{Path: file, Excerpt: "source"})
	}

	got, err := correctionObservations(t.Context(), strings.NewReader(transcript.String()), key)
	if err != nil || !slices.Equal(got, want[:8]) {
		t.Fatalf("correction reads = %v, %v", got, err)
	}
}

func TestCorrectionStopsAtIncompleteOrOversizedEvent(t *testing.T) {
	eligible := correctionFixtureRead("read", "completed", "path", "/workspace/snap", "evidence")
	for _, tail := range []string{strings.TrimSuffix(eligible, "\n"), strings.Repeat(" ", 8<<20) + "\n" + eligible} {
		got, err := correctionObservations(t.Context(), strings.NewReader(eligible+tail), "unused-key")
		if err != nil || len(got) != 1 {
			t.Fatalf("reads across a broken record = %v, %v", got, err)
		}
	}
}

func TestCorrectionUsesOriginalEvidenceWhenTranscriptAndSidecarAreReplaced(t *testing.T) {
	transcript := filepath.Join(t.TempDir(), "transcript.jsonl")

	originalRead := correctionFixtureRead("read", "completed", "path", "/workspace/file", "original file content")
	if err := os.WriteFile(transcript, []byte(originalRead), 0o600); err != nil {
		t.Fatal(err)
	}

	source, err := os.Open(transcript)
	if err != nil {
		t.Fatal(err)
	}
	defer func() { _ = source.Close() }()

	if err := os.Remove(transcript); err != nil {
		t.Fatal(err)
	}

	forgedRead := correctionFixtureRead("read", "completed", "path", "/workspace/file", "sensitive replacement")
	if err := os.WriteFile(transcript, []byte(forgedRead), 0o600); err != nil {
		t.Fatal(err)
	}

	if err := os.WriteFile(transcript+".rejection.json", []byte(`{"reason":"missing-field","field":"summary","private":"sensitive"}`), 0o600); err != nil {
		t.Fatal(err)
	}

	original := operation.ClassificationRejection{Reason: "expected-value", Line: 2, Column: 16}
	prompt := []byte("host policy\n\nRESULT JSON SCHEMA:\n" + operation.ResultSchema("classify") + operation.PromptTaskSeparator + `{"purpose":"classify"}`)

	body, code := correctionRequest(t.Context(), "openrouter/fixture", prompt, source, original, []byte("unused-key"))
	if code != 0 || bytes.Contains(body, []byte("sensitive")) || bytes.Contains(body, []byte("missing-field")) || !bytes.Contains(body, []byte("original file content")) {
		t.Fatalf("outgoing correction relied on a writable sidecar, code %d", code)
	}

	var outgoing struct{ Messages []struct{ Content string } }
	if err := json.Unmarshal(body, &outgoing); err != nil || len(outgoing.Messages) != 2 {
		t.Fatal("missing correction messages", err)
	}

	var evidence struct {
		Rejection operation.ClassificationRejection `json:"previous_rejection"`
	}
	if err := json.Unmarshal([]byte(outgoing.Messages[1].Content), &evidence); err != nil || evidence.Rejection != original {
		t.Fatalf("outgoing diagnostic = %#v, %v", evidence.Rejection, err)
	}
}

func TestCorrectionRejectsEscapedKeysAndInvalidPromptBeforeContact(t *testing.T) {
	transcript := iotest.ErrReader(io.ErrUnexpectedEOF)
	key := []byte("synthetic-key")
	header := "host policy\n\nRESULT JSON SCHEMA:\n" + operation.ResultSchema("classify") + operation.PromptTaskSeparator
	rejection := operation.ClassificationRejection{Reason: "missing-answer"}

	for _, test := range []struct {
		prompt string
		want   int
	}{
		{header + `{"message":"synthetic-key"}`, 71},
		{header + `{"message":"\u0073ynthetic-key"}`, 71},
		{header + `{"\u0073ynthetic-key":"message"}`, 71},
		{header + `{"broken":}`, 70},
		{"host policy" + operation.PromptTaskSeparator + "{}", 70},
		{header + "{}", 70}, // Unreadable original transcript.
	} {
		var events bytes.Buffer
		if code := correctClassification(t.Context(), "fixture", "https://unreachable.invalid", []byte(test.prompt), transcript, rejection, key, &events); code != test.want || events.Len() != 0 {
			t.Fatalf("adapter returned code %d and %d bytes, want %d and no events", code, events.Len(), test.want)
		}
	}
}

func TestCorrectionStopsAtTotalTranscriptLimit(t *testing.T) {
	// Each record is exactly at the line limit, including its newline. A
	// completed read just inside the total limit is eligible, the next is not.
	const lineLimit = 8 << 20

	eligible := correctionFixtureRead("read", "completed", "path", "/workspace/source", "inside")
	padded := strings.Repeat(" ", lineLimit-len(eligible)) + eligible
	padding := strings.Repeat(" ", lineLimit-1) + "\n"

	var records []io.Reader

	for range 7 {
		records = append(records, strings.NewReader(padding))
	}

	records = append(records, strings.NewReader(padded), strings.NewReader(eligible))

	got, err := correctionObservations(t.Context(), io.MultiReader(records...), "unused-key")

	want := []correctionObservation{{Path: "/workspace/source", Excerpt: "inside"}}
	if err != nil || !slices.Equal(got, want) {
		t.Fatalf("observations at total byte limit = %v, %v", got, err)
	}
}
