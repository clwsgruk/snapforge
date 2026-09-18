package runner

import (
	"bytes"
	"encoding/json"
	"net/http"
	"net/http/httptest"
	"os"
	"path/filepath"
	"testing"
	"time"

	"github.com/clwsgruk/snapforge/internal/agent"
)

func TestClientSendsCurrentTuningWithoutHostExecutionSettings(t *testing.T) {
	requests := make(chan agentRequest, 2)

	httpServer := httptest.NewServer(http.HandlerFunc(func(writer http.ResponseWriter, request *http.Request) {
		var input agentRequest

		decoder := json.NewDecoder(request.Body)
		decoder.DisallowUnknownFields()

		decodeErr := decoder.Decode(&input)
		if decodeErr != nil {
			t.Errorf("decode agent request: %v", decodeErr)
			writer.WriteHeader(http.StatusBadRequest)

			return
		}

		select {
		case requests <- input:
		default:
			http.Error(writer, "unexpected extra agent request", http.StatusInternalServerError)

			return
		}

		writeResult(writer, agent.Result{Status: "completed"})
	}))
	defer httpServer.Close()

	options := agent.RuntimeOptions{CPUs: "4", Memory: "8g", PIDs: 512, Timeout: time.Hour}
	client := (&Client{http: &http.Client{Transport: roundTripFunc(func(request *http.Request) (*http.Response, error) {
		request.URL.Host = httpServer.Listener.Addr().String()

		return http.DefaultTransport.RoundTrip(request)
	})}}).WithRuntimeOptions(func(name string) (agent.RuntimeOptions, error) {
		if name != "codex" {
			t.Errorf("profile = %q", name)
		}

		return options, nil
	})
	input := agent.RunInput{Profile: agent.Profile{Name: "codex", Image: "must-not-cross-boundary", Command: []string{"untrusted"}}, Workspace: "/work", OutputDirectory: "/output"}

	_, runErr := client.Run(t.Context(), input)
	if runErr != nil {
		t.Fatalf("dispatch baseline options: %v", runErr)
	}

	options.CPUs = "0.5"

	_, runErr2 := client.Run(t.Context(), input)
	if runErr2 != nil {
		t.Fatalf("dispatch updated options: %v", runErr2)
	}

	first := receiveAgentRequest(t, requests)

	second := receiveAgentRequest(t, requests)
	if first.Options == nil || second.Options == nil {
		t.Fatal("agent request omitted runtime options")
	}

	if first.Options.CPUs != "4" {
		t.Errorf("first CPUs = %q, want 4", first.Options.CPUs)
	}

	if second.Options.CPUs != "0.5" {
		t.Errorf("second CPUs = %q, want 0.5", second.Options.CPUs)
	}

	if first.Profile != "codex" || second.Profile != "codex" {
		t.Errorf("request profiles = %q/%q, want codex/codex", first.Profile, second.Profile)
	}
}

type roundTripFunc func(*http.Request) (*http.Response, error)

func (f roundTripFunc) RoundTrip(request *http.Request) (*http.Response, error) { return f(request) }

func TestRunnerRejectsUnsafeOrInvalidTuningBeforePreparingWorkspace(t *testing.T) {
	tests := []struct {
		name        string
		options     string
		wantMessage string
	}{
		{
			name:        "invalid CPUs",
			options:     `{"cpus":"0","memory":"8g","pids":512,"timeout":60000000000}`,
			wantMessage: "CPUs must be a positive number, for example 0.5 or 4",
		},

		{
			name:        "invalid memory",
			options:     `{"cpus":"1","memory":"1m","pids":512,"timeout":60000000000}`,
			wantMessage: "memory must be at least 6m and fit within a signed 64-bit byte count",
		},
		{
			name:        "zero process limit",
			options:     `{"cpus":"1","memory":"8g","pids":0,"timeout":60000000000}`,
			wantMessage: "process limit and timeout must be positive",
		},
		{
			name:        "zero timeout",
			options:     `{"cpus":"1","memory":"8g","pids":512,"timeout":0}`,
			wantMessage: "process limit and timeout must be positive",
		},
		{name: "image override", options: `{"cpus":"1","memory":"8g","pids":512,"timeout":60000000000,"image":"other"}`, wantMessage: "invalid request"},
		{
			name:        "environment injection",
			options:     `{"cpus":"1","memory":"8g","pids":512,"timeout":60000000000,"environment":{"TOKEN":"secret"}}`,
			wantMessage: "invalid request",
		},
		{
			name:        "host network override",
			options:     `{"cpus":"1","memory":"8g","pids":512,"timeout":60000000000,"network":"host"}`,
			wantMessage: "invalid request",
		},
	}
	for _, tc := range tests {
		t.Run(tc.name, func(t *testing.T) {
			root := t.TempDir()
			workspace, output := filepath.Join(root, "workspace"), filepath.Join(root, "output")
			s := &server{root: root, profiles: map[string]agent.Profile{"codex": {Name: "codex", Image: "trusted-image", Command: []string{"true"}}}}

			payload, err := json.Marshal(map[string]any{
				"profile": "codex", "workspace": workspace, "output": output,
				"task":    agent.Task{Repository: "example/project", BaseSHA: "0123456789012345678901234567890123456789"},
				"options": json.RawMessage(tc.options),
			})
			if err != nil {
				t.Fatalf("encode tuning request: %v", err)
			}

			request := httptest.NewRequest(http.MethodPost, "/v1/agent", bytes.NewReader(payload))
			response := httptest.NewRecorder()
			s.agent(response, request)

			if response.Code != http.StatusBadRequest {
				t.Errorf("status = %d, want %d; body=%s", response.Code, http.StatusBadRequest, response.Body)
			}

			var failure struct {
				Error string `json:"error"`
			}
			if err := json.Unmarshal(response.Body.Bytes(), &failure); err != nil {
				t.Fatalf("decode rejection response: %v", err)
			}

			if failure.Error != tc.wantMessage {
				t.Errorf("error = %q, want %q", failure.Error, tc.wantMessage)
			}

			entries, err := os.ReadDir(root)
			if err != nil {
				t.Fatalf("read runner root after rejection: %v", err)
			}

			if len(entries) != 0 {
				t.Errorf("rejected tuning prepared runner paths: %v", entries)
			}
		})
	}
}

func receiveAgentRequest(t *testing.T, requests <-chan agentRequest) agentRequest {
	t.Helper()

	select {
	case request := <-requests:
		return request
	case <-time.After(time.Second):
		t.Fatal("timed out waiting for recorded agent request")

		return agentRequest{}
	}
}
