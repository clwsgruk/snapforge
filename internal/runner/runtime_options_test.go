package runner

import (
	"bytes"
	"encoding/json"
	"net/http"
	"net/http/httptest"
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
			t.Error(decodeErr)
			writer.WriteHeader(http.StatusBadRequest)

			return
		}

		requests <- input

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

	first, second := <-requests, <-requests
	if first.Options.CPUs != "4" || second.Options.CPUs != "0.5" {
		t.Fatalf("options did not change between requests: %+v, %+v", first.Options, second.Options)
	}
}

type roundTripFunc func(*http.Request) (*http.Response, error)

func (f roundTripFunc) RoundTrip(request *http.Request) (*http.Response, error) { return f(request) }

func TestRunnerRejectsUnsafeOrInvalidTuningBeforePreparingWorkspace(t *testing.T) {
	root := t.TempDir()

	s := &server{root: root, profiles: map[string]agent.Profile{"codex": {Name: "codex"}}}
	for _, options := range []string{
		`{"cpus":"0","memory":"8g","pids":512,"timeout":60000000000}`,
		`{"cpus":"1","memory":"8g","pids":512,"timeout":60000000000,"image":"other"}`,
		`{"cpus":"1","memory":"8g","pids":512,"timeout":60000000000,"environment":{"TOKEN":"secret"}}`,
		`{"cpus":"1","memory":"8g","pids":512,"timeout":60000000000,"network":"host"}`,
	} {
		payload, err := json.Marshal(map[string]any{"profile": "codex", "workspace": root, "output": root, "options": json.RawMessage(options)})
		if err != nil {
			t.Fatalf("encode tuning request: %v", err)
		}

		request := httptest.NewRequest(http.MethodPost, "/v1/agent", bytes.NewReader(payload))
		response := httptest.NewRecorder()
		s.agent(response, request)

		if response.Code != http.StatusBadRequest {
			t.Errorf("options %s: status=%d, body=%s", options, response.Code, response.Body)
		}
	}
}
