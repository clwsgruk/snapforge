package agent

import (
	"bytes"
	"encoding/json"
	"fmt"
	"os"
	"path/filepath"
	"strings"
	"testing"

	"github.com/clwsgruk/snapforge/internal/agentruntime"
	"github.com/clwsgruk/snapforge/internal/operation"
	"hegel.dev/go/hegel"
)

const answerTestKey = "synthetic-provider-key"

func classificationTextEvent(t *testing.T, id, text string) string {
	t.Helper()

	data, err := json.Marshal(map[string]any{"type": "text", "part": map[string]string{"messageID": id, "text": text}})
	if err != nil {
		t.Fatal(err)
	}

	return string(data) + "\n"
}

const validClassifierAnswer = `{"status":"completed","summary":"done","evidence":[],"disposition":"unknown","confidence":0.2}`

// Exercise the real decoder, the same private sidecars as the entrypoint and the
// public session recorder. Return the same public stage as the container caller.
func runSessionAdapter(t *testing.T, directory, events, answer string) (Result, int, error) {
	t.Helper()

	event := classificationTextEvent(t, "last", answer)
	if err := os.WriteFile(filepath.Join(directory, events), []byte(event), 0o600); err != nil {
		t.Fatal(err)
	}

	output, diagnostic, code := agentruntime.ClassificationAnswer(strings.NewReader(event), MaintenanceResultContract, []byte(answerTestKey))
	if code != 0 {
		if len(output) != 0 {
			t.Fatalf("rejected classifier result returned %d private bytes", len(output))
		}

		private, err := json.Marshal(diagnostic)
		if err != nil {
			t.Fatal(err)
		}

		if err := os.WriteFile(filepath.Join(directory, events+".rejection.json"), private, 0o600); err != nil {
			t.Fatal(err)
		}

		stage := classifierRetryStage(code)
		if code == 71 {
			stage = "agent-answer-credential"
		}

		return Result{}, code, &stageFailure{stage: stage}
	}

	if err := os.WriteFile(filepath.Join(directory, "result.json"), output, 0o600); err != nil {
		t.Fatal(err)
	}

	result, err := providerResult(directory, []byte(answerTestKey), Task{Purpose: Classify, OutputContract: MaintenanceResultContract})

	return result, code, err
}

func TestClassifierRejectionsBelongToTheirInvocation(t *testing.T) {
	input := boundaryRunInput(t)
	input.Task.Purpose, input.EvidenceName = Classify, "job-42"

	const secret = "synthetic-private-name"

	cases := []struct{ first, retry, firstMessage, retryMessage string }{
		{"{}\n{}", strings.Replace(validClassifierAnswer, "0.2", `"likely"`, 1), "Extra content after JSON at line 2, column 1.", "Expected number for confidence. Received type string."},
		{"{\n  \"confidence\" 0.2}", "", "Expected a colon at line 2, column 16.", "The session ended without a final classifier answer."},
		{"{\"é\" X", "{\"summary\":\"a\u0000b\"}", "Expected a colon at line 1, column 6.", "Invalid control character in JSON at line 1, column 14."},
		{"```json\n{}\n```", validClassifierAnswer, "The classifier enclosed its answer in a Markdown code fence.", "unknown (confidence 0.2)\n\ndone"},
		{`{"synthetic-private-name":2}`, "{", "The classifier answer contained a field outside the schema.", "Expected a double-quoted property name at line 1, column 2."},
		{`{"summary":{"synthetic-private-name":1,"synthetic-private-name":2}}`, `{"synthetic-provider-key`, "The classifier answer contained a duplicate JSON field.", "The classifier answer was withheld because it contained a credential."},
	}

	for _, tc := range cases {
		directory := t.TempDir()

		_, code, _ := runSessionAdapter(t, directory, "transcript.jsonl", tc.first)
		if code == 0 {
			t.Fatal("fixture first answer unexpectedly passed")
		}

		first := classificationTextEvent(t, "last", tc.first)

		first += fmt.Sprintf("{\"type\":\"snapforge_format_retry\",\"code\":%d}\n", code)
		if err := os.WriteFile(filepath.Join(directory, "transcript.jsonl"), []byte(first), 0o600); err != nil {
			t.Fatal(err)
		}

		result, _, runErr := runSessionAdapter(t, directory, "retry-events.jsonl", tc.retry)

		audit := EvidenceRecorder{Directory: t.TempDir()}
		if err := audit.recordSessions(input, "model", directory, result, runErr, false); err != nil {
			t.Fatal(err)
		}

		if len(audit.Files) != 2 {
			t.Fatalf("got %d sessions", len(audit.Files))
		}

		for i, ref := range audit.Files {
			data, err := os.ReadFile(filepath.Join(audit.Directory, ref.Name))
			if err != nil || !ref.SafeContent(data) || bytes.Contains(data, []byte(secret)) || bytes.Contains(data, []byte(answerTestKey)) {
				t.Fatal("unsafe published record", err)
			}

			var session operation.AgentSession
			if err := json.Unmarshal(data, &session); err != nil {
				t.Fatal(err)
			}

			want := []string{tc.firstMessage, tc.retryMessage}[i]
			if session.Result != want || (session.Status == "retried") != (i == 0) ||
				(session.ValidatedFor != "") != (i == 1 && runErr == nil) {
				t.Fatalf("%s: result %q status %q validated for %q; want %q", ref.Name, session.Result, session.Status, session.ValidatedFor, want)
			}
		}
	}
}

func TestClassifierRejectionParserPositions(t *testing.T) {
	const (
		file   = "events.rejection.json"
		reason = "expected-value"
	)

	directory := t.TempDir()

	root, err := os.OpenRoot(directory)
	if err != nil {
		t.Fatal(err)
	}

	defer func() { _ = root.Close() }()

	hegel.Test(t, func(ht *hegel.T) {
		line := hegel.Draw(ht, hegel.Integers(0, 65538))
		column := hegel.Draw(ht, hegel.Integers(0, 65538))
		status := hegel.Draw(ht, hegel.SampledFrom([]string{"retried", "agent-answer-json", "agent-answer-fields", "completed"}))

		d := operation.ClassificationRejection{Reason: reason, Line: line, Column: column}

		data, err := json.Marshal(d)
		if err != nil {
			ht.Fatal(err)
		}

		if err := os.WriteFile(filepath.Join(directory, file), data, 0o600); err != nil {
			ht.Fatal(err)
		}

		want := ""
		if line >= 1 && line <= 65537 && column >= 1 && column <= 65537 && status == "agent-answer-json" {
			want = fmt.Sprintf("Expected a JSON value at line %d, column %d.", line, column)
		}

		if got := readClassificationRejection(root, "events", status); got != want {
			ht.Fatalf("%d,%d %s: got %q want %q", line, column, status, got, want)
		}
	})
}

func TestClassifierDiscardsMalformedSidecars(t *testing.T) {
	root, err := os.OpenRoot(t.TempDir())
	if err != nil {
		t.Fatal(err)
	}
	defer func() { _ = root.Close() }()

	for _, sidecar := range []string{
		`{"reason":"wrong-type","field":"injected","actual":"string"}`,
		`{"reason":"wrong-type","field":"confidence","actual":"injected"}`,
		`{"reason":"wrong-type","field":"confidence","actual":"number"}`,
		`{"reason":"expected-value","line":1,"column":1,"arbitrary":"secret"}`,
		`{"reason":"missing-answer","reason":"markdown-fence"}`,
		`{"reason":"unknown-field","line":1,"column":1}`,
		`{"reason":"unknown-field","field":"confidence"}`,
		`{"reason":"unknown-field"}{}`,
		`{"reason":"missing-field","field":"evidence-item"}`,
		`{"reason":"too-large"}`,
		`{"reason":"credential"}`,
		`{"reason":"invalid-fields","field":"summary"}`,
		strings.Repeat("a", 257),
	} {
		if err := os.WriteFile(filepath.Join(root.Name(), "events.rejection.json"), []byte(sidecar), 0o600); err != nil {
			t.Fatal(err)
		}

		if got := readClassificationRejection(root, "events", "agent-answer-fields"); got != "" {
			t.Fatalf("unexpected public diagnostic %q for %q", got, sidecar)
		}
	}
}

func TestClassifierSchemaFallbackIsBoundToFieldRejections(t *testing.T) {
	root, err := os.OpenRoot(t.TempDir())
	if err != nil {
		t.Fatal(err)
	}
	defer func() { _ = root.Close() }()

	if err := os.WriteFile(filepath.Join(root.Name(), "events.rejection.json"), []byte(`{"reason":"invalid-fields"}`), 0o600); err != nil {
		t.Fatal(err)
	}

	for stage, want := range map[string]string{
		"agent-answer-fields": "The classifier answer did not match the required result schema.",
		"agent-answer-json":   "", "retried": "",
	} {
		if got := readClassificationRejection(root, "events", stage); got != want {
			t.Errorf("stage %s: got %q; want %q", stage, got, want)
		}
	}
}

func TestClassifierFormatRetryRequiresMatchingFinalMarker(t *testing.T) {
	directory := t.TempDir()

	root, err := os.OpenRoot(directory)
	if err != nil {
		t.Fatal(err)
	}

	defer func() { _ = root.Close() }()

	const sidecar = `{"reason":"missing-field","field":"confidence"}`
	if err := os.WriteFile(filepath.Join(directory, "events.rejection.json"), []byte(sidecar), 0o600); err != nil {
		t.Fatal(err)
	}

	hegel.Test(t, func(ht *hegel.T) {
		code := hegel.Draw(ht, hegel.Integers(65, 71))
		trailing := hegel.Draw(ht, hegel.SampledFrom([]string{"", "\n", `{"type":"text"}`, "invalid"}))
		events := fmt.Sprintf("{\"type\":\"snapforge_format_retry\",\"code\":%d}\n%s", code, trailing)
		stage := sessionEvents(strings.NewReader(events), nil, false).retryStage
		got := readClassificationRejection(root, "events", stage)

		want := ""
		if code == 69 && strings.TrimSpace(trailing) == "" {
			want = "The classifier answer is missing the required field confidence."
		}

		if got != want {
			ht.Fatalf("marker %d followed by %q: got %q want %q", code, trailing, got, want)
		}
	})
}
