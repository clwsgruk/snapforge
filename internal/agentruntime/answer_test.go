package agentruntime

import (
	"bytes"
	"encoding/json"
	"fmt"
	"io"
	"reflect"
	"strings"
	"testing"
	"testing/iotest"
	"unicode/utf8"

	"github.com/clwsgruk/snapforge/internal/operation"
	"hegel.dev/go/hegel"
)

const (
	answerContractV1 = "maintenance-agent-result-v1"
	completeVerdict  = `{"status":"completed","summary":"done","evidence":[],"disposition":"unknown","confidence":%s}`
)

func answerStream(t testing.TB, answer string) string {
	t.Helper()

	wire, err := json.Marshal(map[string]any{"type": "text", "part": map[string]string{"messageID": "message", "text": answer}})
	if err != nil {
		t.Fatal(err)
	}

	return string(wire) + "\n"
}

func TestClassificationAnswerUsesPromptedSchema(t *testing.T) {
	hegel.Test(t, func(ht *hegel.T) {
		summary := hegel.Draw(ht, hegel.Text())
		missing := hegel.Draw(ht, hegel.SampledFrom([]string{"", "status", "summary", "evidence", "confidence", "disposition"}))
		disposition := hegel.Draw(ht, hegel.SampledFrom([]string{"transient", "non-transient", "unknown", "blocked", "invented"}))
		confidence := hegel.Draw(ht, hegel.Integers(-1, 101))
		value := map[string]any{
			"status": "completed", "summary": summary, "disposition": disposition,
			"evidence": []string{summary}, "confidence": float64(confidence) / 100,
		}
		delete(value, missing)

		wire, err := json.Marshal(value)
		if err != nil {
			ht.Fatal(err)
		}

		_, valid := operation.CheckAnswer("classify", wire, nil)

		result, diagnostic, code := ClassificationAnswer(strings.NewReader(answerStream(t, string(wire))), operation.ResultContract, nil)
		if valid && (code != 0 || !bytes.Equal(result, wire) || diagnostic.Reason != "") ||
			!valid && (code != 69 || result != nil || diagnostic.Reason == "") {
			ht.Fatalf("schema-valid %v: code %d, result %s, diagnostic %+v", valid, code, result, diagnostic)
		}
	})
}

func TestClassificationAnswerKeepsPrivateSchemaValidResult(t *testing.T) {
	for _, summary := range []string{"-----BEGIN PRIVATE KEY-----", strings.Repeat("long summary ", 2400)} {
		input := strings.Replace(fmt.Sprintf(completeVerdict, "0.500000000000000000000"), "done", summary, 1)

		if public, valid := operation.CheckAnswer("classify", []byte(input), nil); public != nil || !valid {
			t.Fatal("fixture must be schema-valid with its public copy withheld")
		}

		result, diagnostic, code := ClassificationAnswer(strings.NewReader(answerStream(t, input)), operation.ResultContract, nil)
		if code != 0 || string(result) != input || diagnostic.Reason != "" {
			t.Fatalf("private result changed: code %d, diagnostic %+v", code, diagnostic)
		}
	}
}

func TestClassificationAnswerLegacyNormalization(t *testing.T) {
	const input = `{"output_contract":"maintenance-agent-result-v1","evidence":"one line","disposition":"unknown","confidence":0.2}`

	result, diagnostic, code := ClassificationAnswer(strings.NewReader(answerStream(t, input)), answerContractV1, nil)

	var got map[string]any

	want := map[string]any{"evidence": []any{"one line"}, "disposition": "unknown", "confidence": 0.2}
	if code != 0 || diagnostic.Reason != "" || json.Unmarshal(result, &got) != nil || !reflect.DeepEqual(want, got) {
		t.Fatalf("legacy result %s, diagnostic %+v, code %d", result, diagnostic, code)
	}
}

func TestClassificationAnswerPrecisionAcrossContracts(t *testing.T) {
	for _, c := range []struct {
		number       string
		strict, old  bool
		legacyNumber string
	}{
		{"1.00000000000000001", false, true, "1"},
		{"-1e-400", false, true, "-0"},
		{"1e-400", true, true, "0"},
		{"1000e-3", true, true, "1"},
		{"-0", true, true, "0"},
		{"1e400", false, false, ""},
		{"1.001", false, false, ""},
		{"1.000", true, true, "1"},
	} {
		answer := fmt.Sprintf(completeVerdict, c.number)
		for contract, valid := range map[string]bool{operation.ResultContract: c.strict, answerContractV1: c.old} {
			result, diagnostic, code := ClassificationAnswer(strings.NewReader(answerStream(t, answer)), contract, nil)

			if !valid {
				want := operation.ClassificationRejection{Reason: "invalid-value", Field: "confidence"}
				if code != 69 || result != nil || diagnostic != want {
					t.Fatalf("%s %s: got %s, %d, %+v", contract, c.number, result, code, diagnostic)
				}

				continue
			}

			normalized := contract == answerContractV1 && bytes.Contains(result, []byte(`"confidence":`+c.legacyNumber+`,`))

			verbatim := contract == operation.ResultContract && string(result) == answer
			if code != 0 || !normalized && !verbatim {
				t.Fatalf("%s %s: code %d, output %s", contract, c.number, code, result)
			}
		}
	}
}

func TestClassificationAnswerPositionsUseUnicodeCharacters(t *testing.T) {
	hegel.Test(t, func(ht *hegel.T) {
		value, err := json.Marshal(hegel.Draw(ht, hegel.Text()))
		if err != nil {
			ht.Fatal(err)
		}

		whitespace := hegel.Draw(ht, hegel.FromRegex(`[ \t\r\n]{0,65}`, true))
		prefix := "[" + whitespace + string(value)
		input := prefix + " x]"
		lines := strings.Split(prefix, "\n")
		expected := operation.ClassificationRejection{Reason: "expected-comma", Line: len(lines), Column: 2 + utf8.RuneCountInString(lines[len(lines)-1])}

		result, diagnostic, code := ClassificationAnswer(strings.NewReader(answerStream(t, input)), operation.ResultContract, nil)
		if result != nil || code != 68 || diagnostic != expected {
			ht.Fatalf("malformed array %q: got %+v with code %d, want %+v", input, diagnostic, code, expected)
		}
	})
}

func TestClassificationAnswerSyntaxDiagnostics(t *testing.T) {
	for _, c := range []struct {
		answer, reason string
		line, column   int
	}{
		{`{"key":"unterminated`, "unterminated-string", 1, 8},
		{`{"key":"abc\`, "unterminated-string", 1, 8},
		{`{"a":"abc\z!"}`, "invalid-escape", 1, 10},
		{`{"a":"abc\u12x4"}`, "invalid-escape", 1, 11},
		{"{\n 🦊", "expected-property-name", 2, 2},
		{"[false\n", "expected-comma", 2, 1},
		{`[1e+]`, "expected-comma", 1, 3},
		{`[true,tru]`, "expected-value", 1, 7},
		{"```JSON\r{}\r```", "markdown-fence", 0, 0},
		{`{"value": Infinity}`, "invalid-json", 0, 0},
	} {
		result, diagnostic, code := ClassificationAnswer(strings.NewReader(answerStream(t, c.answer)), operation.ResultContract, nil)

		want := operation.ClassificationRejection{Reason: c.reason, Line: c.line, Column: c.column}
		if result != nil || code != 68 || diagnostic != want {
			t.Errorf("answer %q: got code %d, %+v; want 68, %+v", c.answer, code, diagnostic, want)
		}
	}
}

func TestClassificationAnswerRejectsPrivateAndInvalidStrings(t *testing.T) {
	const key = "synthetic-private-key"
	for _, c := range []struct {
		answer, reason string
		code           int
	}{
		{`{"synthetic-\u0070rivate-key":false}`, "credential", 71},
		{`{"extra":[{"name":"synthetic-\u0070rivate-key","name":"safe"}]}`, "credential", 71},
		{`{"synthetic-private-key`, "credential", 71},
		{`{"extra":[{"name":0,"\u006eame":1}]}`, "duplicate-field", 69},
		{strings.Replace(fmt.Sprintf(completeVerdict, "1"), "done", `\uD801`, 1), "invalid-json", 68},
	} {
		result, diagnostic, code := ClassificationAnswer(strings.NewReader(answerStream(t, c.answer)), operation.ResultContract, []byte(key))
		if code != c.code || result != nil || diagnostic != (operation.ClassificationRejection{Reason: c.reason}) {
			t.Fatalf("got code %d, diagnostic %+v; want %d %s", code, diagnostic, c.code, c.reason)
		}
	}
}

func TestClassificationAnswerDoesNotAcceptInterruptedStream(t *testing.T) {
	good := fmt.Sprintf(completeVerdict, "1")
	events := io.MultiReader(strings.NewReader(answerStream(t, good)), iotest.ErrReader(io.ErrUnexpectedEOF))

	result, diagnostic, code := ClassificationAnswer(events, operation.ResultContract, nil)
	if result != nil || code != 70 || diagnostic.Reason != "" {
		t.Fatalf("interrupted stream: result %s, diagnostic %+v, code %d", result, diagnostic, code)
	}
}

func TestClassificationRequiresExplicitContract(t *testing.T) {
	for _, version := range []string{"", "maintenance-agent-result-v3"} {
		answer := answerStream(t, fmt.Sprintf(completeVerdict, "0.25"))

		result, diagnostic, code := ClassificationAnswer(strings.NewReader(answer), version, nil)
		if code != 64 || result != nil || diagnostic != (operation.ClassificationRejection{}) {
			t.Fatalf("unknown contract %q returned code %d, diagnostic %+v", version, code, diagnostic)
		}
	}
}
