package agent

import (
	"bytes"
	"encoding/json"
	"encoding/pem"
	"fmt"
	"io"
	"net/http"
	"net/http/httptest"
	"os"
	"os/exec"
	"path/filepath"
	"reflect"
	"strings"
	"testing"

	"github.com/clwsgruk/snapforge/internal/operation"
)

func correctionReply(content string) string {
	encoded, err := json.Marshal(content)
	if err != nil {
		panic(err)
	}

	return `{"choices":[{"finish_reason":"stop","message":{"content":` + string(encoded) +
		`}}],"usage":{"prompt_tokens":7,"completion_tokens":6,"cost":0.02}}`
}

// Use a real HTTPS endpoint to verify the request that crosses the production adapter boundary.
func correctionProvider(t *testing.T, status int, reply string) <-chan []byte {
	t.Helper()

	requests := make(chan []byte, 2)

	server := httptest.NewTLSServer(http.HandlerFunc(func(w http.ResponseWriter, req *http.Request) {
		if req.Method != http.MethodPost || req.URL.Path != "/api/v1/chat/completions" ||
			req.Header.Get("Authorization") != "Bearer synthetic-provider-key" {
			t.Errorf("unexpected correction request to %s %s", req.Method, req.URL.Path)
		}

		body, err := io.ReadAll(req.Body)
		if err != nil {
			t.Errorf("read correction request: %v", err)
		}

		requests <- body

		w.Header().Set("Content-Type", "application/json")

		if status != 0 {
			w.WriteHeader(status)
		}

		if _, err := io.WriteString(w, reply); err != nil {
			t.Errorf("write correction reply: %v", err)
		}
	}))
	t.Cleanup(server.Close)

	dir := t.TempDir()

	cert := filepath.Join(dir, "test-ca.pem")
	if err := os.WriteFile(cert, pem.EncodeToMemory(&pem.Block{Type: "CERTIFICATE", Bytes: server.Certificate().Raw}), 0o600); err != nil {
		t.Fatal(err)
	}

	t.Setenv("SSL_CERT_FILE", cert)

	config := bytes.ReplaceAll(openCodeConfig, []byte("https://openrouter.ai/api/v1"), []byte(server.URL+"/api/v1"))

	path := filepath.Join(dir, "opencode.json")
	if err := os.WriteFile(path, config, 0o600); err != nil {
		t.Fatal(err)
	}

	t.Setenv("SNAPFORGE_OPENCODE_CONFIG", path)

	return requests
}

func checkCorrectionRequest(t *testing.T, requests <-chan []byte, retryReason, task string, wantRead bool) {
	t.Helper()

	if retryReason == "" {
		if len(requests) != 0 {
			t.Fatal("unexpected correction on an ineligible response")
		}

		return
	}

	if len(requests) != 1 {
		t.Fatalf("expected one correction request, got %d", len(requests))
	}

	body := <-requests

	var req struct {
		Model    string
		Messages []struct{ Role, Content string }
		Provider struct {
			Require bool `json:"require_parameters"`
		}
		Format struct {
			Type   string
			Schema struct {
				Name   string
				Strict bool
				Schema json.RawMessage
			} `json:"json_schema"`
		} `json:"response_format"`
		Tools json.RawMessage
	}

	if err := json.Unmarshal(body, &req); err != nil {
		t.Fatal(err)
	}

	if req.Model != "z-ai/glm-5.3-flash" || !req.Provider.Require || len(req.Tools) > 0 ||
		req.Format.Type != "json_schema" || !req.Format.Schema.Strict || req.Format.Schema.Name != "classification" {
		t.Fatal("missing strict schema, model, or tool-free routing contract")
	}

	checkCorrectionSchema(t, req.Format.Schema.Schema)

	if len(req.Messages) != 2 || req.Messages[0].Role != "system" || req.Messages[1].Role != "user" {
		t.Fatal("unexpected message roles")
	}

	instructions, _, found := strings.Cut(instructionsFor(Classify), "\n\nRESULT JSON SCHEMA:\n")
	if !found || !strings.HasPrefix(req.Messages[0].Content, instructions+"\n\n") ||
		strings.Contains(req.Messages[0].Content, task) || !strings.Contains(req.Messages[0].Content, "tool-free") ||
		!strings.Contains(instructions, fmt.Sprintf("%.2f", operation.ClassificationStrongConfidence)) {
		t.Fatal("correction must retain the original host guidance and keep job evidence in the user message")
	}

	checkCorrectionEvidence(t, body, req.Messages[1].Content, task, retryReason, wantRead)
}

func checkCorrectionSchema(t *testing.T, wire json.RawMessage) {
	t.Helper()

	var original, actual map[string]any
	if err := json.Unmarshal([]byte(operation.ResultSchema(Classify)), &original); err != nil {
		t.Fatal(err)
	}

	if err := json.Unmarshal(wire, &actual); err != nil {
		t.Fatal(err)
	}

	properties, _ := original["properties"].(map[string]any)

	confidence, ok := properties["confidence"].(map[string]any)
	if !ok {
		t.Fatal("classifier schema missing confidence")
	}

	levels := make([]any, 21)
	for n := range levels {
		levels[n] = float64(5*n) / 100
	}

	confidence["enum"] = levels

	if !reflect.DeepEqual(original, actual) {
		t.Fatal("correction schema must preserve the canonical contract and offer in-range confidence choices")
	}
}

func checkCorrectionEvidence(t *testing.T, body []byte, content, task, retryReason string, wantRead bool) {
	t.Helper()

	var evidence struct {
		Job       json.RawMessage
		Rejection struct{ Reason string }          `json:"previous_rejection"`
		Reads     []struct{ Path, Excerpt string } `json:"checkout_observations"`
	}
	if err := json.Unmarshal([]byte(content), &evidence); err != nil {
		t.Fatal(err)
	}

	var actualTask bytes.Buffer
	if err := json.Compact(&actualTask, evidence.Job); err != nil || actualTask.String() != task || !validCorrectionReason(retryReason, evidence.Rejection.Reason) {
		t.Fatal("correction did not receive the original task and validator feedback")
	}

	if bytes.Contains(body, []byte("sensitive fixture text")) || bytes.Contains(body, []byte("synthetic-provider-key")) {
		t.Fatal("correction contains rejected text or credential")
	}

	if wantRead && (len(evidence.Reads) != 1 || evidence.Reads[0].Path != "/workspace/snap/snapcraft.yaml" ||
		!strings.Contains(evidence.Reads[0].Excerpt, "source fixture for the correction")) {
		t.Fatal("correction lost the first session's source observations")
	}
}

func validCorrectionReason(retry, reason string) bool {
	switch retry {
	case "Retry after invalid classifier JSON.":
		return reason == "invalid-json" || reason == "expected-value"
	case "Retry after invalid classifier fields.":
		return reason == "invalid-fields" || reason == "wrong-type" || reason == "missing-field"
	case "Retry after missing classifier answer.":
		return reason == "missing-answer"
	default:
		return false
	}
}

func TestCorrectionReasonUsesBoundedDecoderFacts(t *testing.T) {
	const script = `import json,runpy,sys
adapter=runpy.run_path("container/classification-correction.py")
print(json.dumps(adapter["rejection"](sys.argv[1],sys.argv[2]), sort_keys=True, separators=(",",":")))`

	transcript := filepath.Join(t.TempDir(), "transcript.jsonl")
	for _, test := range []struct{ code, wire, want string }{
		{"68", `{"reason":"missing-field","field":"confidence"}`, `{"reason":"invalid-json"}`},
		{"68", `{"reason":"expected-colon","line":2,"column":16}`, `{"column":16,"line":2,"reason":"expected-colon"}`},
		{"68", `{"reason":[]}`, `{"reason":"invalid-json"}`},
		{"68", `{"reason":"private fixture"}`, `{"reason":"invalid-json"}`},
		{"68", strings.Repeat(" ", 513) + `{"reason":"expected-colon"}`, `{"reason":"invalid-json"}`},
		{"68", `{"reason":"extra-data","line":17,"column":65538,"actual":"private fixture","field":[]}`, `{"reason":"extra-data"}`},
		{"69", `{"reason":"wrong-type","actual":"string","field":"confidence","unexpected":"private fixture"}`, `{"actual":"string","field":"confidence","reason":"wrong-type"}`},
	} {
		if err := os.WriteFile(transcript+".rejection.json", []byte(test.wire), 0o600); err != nil {
			t.Fatal(err)
		}

		cmd := exec.CommandContext(t.Context(), "python3", "-I", "-c", script, transcript, test.code)

		got, err := cmd.Output()
		if err != nil || strings.TrimSpace(string(got)) != test.want {
			t.Fatalf("correction reason = %q, %v; want %s", got, err, test.want)
		}
	}
}
