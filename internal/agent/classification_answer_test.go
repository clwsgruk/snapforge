package agent

import (
	"encoding/json"
	"errors"
	"os/exec"
	"path/filepath"
	"reflect"
	"strings"
	"testing"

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

func runClassificationAnswer(t *testing.T, events string) ([]byte, int) {
	t.Helper()

	cmd := exec.CommandContext(t.Context(), "python3", "-I", filepath.Join("container", "classification-answer.py"))
	cmd.Env = []string{"OPENROUTER_API_KEY=" + answerTestKey}
	cmd.Stdin = strings.NewReader(events)

	output, err := cmd.CombinedOutput()
	if err == nil {
		return output, 0
	}

	exit, ok := errors.AsType[*exec.ExitError](err)
	if !ok {
		t.Fatal(err)
	}

	return output, exit.ExitCode()
}

func TestClassifierPreservesOnlyLastMessageAcrossTextParts(t *testing.T) {
	hegel.Test(t, func(ht *hegel.T) {
		want := Result{
			Status: ResultCompleted, Summary: hegel.Draw(ht, hegel.Text()),
			Evidence:    []string{hegel.Draw(ht, hegel.Text())},
			Disposition: hegel.Draw(ht, hegel.SampledFrom([]string{"transient", "non-transient", "blocked", "unknown"})),
			Confidence:  float64(hegel.Draw(ht, hegel.Integers(0, 1000))) / 1000,
		}

		answer, err := json.Marshal(map[string]any{
			"status": want.Status, "summary": want.Summary, "evidence": want.Evidence,
			"confidence": want.Confidence, "disposition": want.Disposition,
		})
		if err != nil {
			ht.Fatal(err)
		}

		runes := []rune(string(answer))
		cut := hegel.Draw(ht, hegel.Integers(0, len(runes)))
		events := classificationTextEvent(t, "old", `{"disposition":"blocked","confidence":1}`) +
			"[]\n" + classificationTextEvent(t, "final", string(runes[:cut])) + classificationTextEvent(t, "final", string(runes[cut:]))
		out, code := runClassificationAnswer(t, events)

		got, err := decodeMaintenanceResult(out)
		if err != nil || code != 0 || !reflect.DeepEqual(got, want) {
			ht.Fatalf("final answer = %+v, code %d, error %v; want %+v", got, code, err, want)
		}
	})
}

func TestClassificationAnswerRejectsInvalidFinalTextPrivately(t *testing.T) {
	const valid = `{"disposition":"transient","confidence":0.8}`

	for _, tc := range []struct {
		answer, suffix string
		exit           int
	}{
		{answer: valid, suffix: `{"type":"tool_use","part":{}}`, exit: 67},
		{answer: valid, suffix: `{"type":"step_start","part":{"messageID":"new"}}`, exit: 67},
		{answer: valid, suffix: `{"type":"step_start","part":{}}`, exit: 67},
		{answer: valid, suffix: `{"type":"step_finish","part":{"reason":"tool-calls"}}`, exit: 67},
		{answer: strings.Replace(valid, "0.8", ".8", 1), exit: 68},
		{answer: valid + valid, exit: 68},
		{answer: strings.Replace(valid, "0.8", "true", 1), exit: 69},
		{answer: strings.Replace(valid, "0.8", "1.001", 1), exit: 69},
		{answer: strings.Replace(valid, "0.8", "0.8,\"confidence\":1", 1), exit: 69},
		{answer: strings.Replace(valid, "transient", `synthetic-\u0070rovider-key`, 1), exit: 71},
		{answer: `{"disposition":"synthetic-\u0070rovider-key","disposition":"blocked","confidence":1}`, exit: 71},
	} {
		output, code := runClassificationAnswer(t, classificationTextEvent(t, "previous", valid)+classificationTextEvent(t, "final", tc.answer)+tc.suffix)
		if len(output) != 0 || code != tc.exit {
			t.Fatalf("rejected answer returned %d bytes and code %d; want no output and %d", len(output), code, tc.exit)
		}
	}
}

func TestClassificationAnswerSizeLimitCountsUTF8Bytes(t *testing.T) {
	const start = `{"disposition":"unknown","confidence":0,"summary":"`

	for _, size := range []int{65535, 65536, 65537} {
		padding := size - len(start) - 2
		summary := strings.Repeat("é", padding/2) + strings.Repeat("a", padding%2)
		events := classificationTextEvent(t, "final", start) + classificationTextEvent(t, "final", summary+`"}`)

		output, code := runClassificationAnswer(t, events)
		if size > 65536 {
			if code != 65 || len(output) != 0 {
				t.Fatalf("oversize answer produced %d bytes, exit %d", len(output), code)
			}

			continue
		}

		result, err := decodeMaintenanceResult(output)
		if err != nil || code != 0 || result.Summary != summary {
			t.Fatalf("valid %d-byte answer was altered: exit %d, error %v", size, code, err)
		}
	}
}
