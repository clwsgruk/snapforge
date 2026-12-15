package agentruntime

import (
	"bytes"
	"context"
	"encoding/json"
	"io"
	"net/http"
	"net/http/httptest"
	"strings"
	"sync/atomic"
	"testing"

	"github.com/go-json-experiment/json/jsontext"
)

func checkCorrectionEvents(t *testing.T, got, want string) {
	t.Helper()
	// Object member order is immaterial. Preserve event order and reject duplicate keys.
	canonical := func(events string) string {
		array := jsontext.Value("[" + strings.ReplaceAll(strings.TrimSuffix(events, "\n"), "\n", ",") + "]")
		if err := array.Canonicalize(); err != nil {
			t.Fatal(err)
		}

		return string(array)
	}
	if canonical(got) != canonical(want) {
		t.Fatalf("private events = %q, want %q", got, want)
	}
}

func TestCorrectionProviderErrorsAndUsage(t *testing.T) {
	const withUsage = `,"usage":{"prompt_tokens":7,"completion_tokens":6,"cost":0.02,"id":"private ID"}`

	for _, test := range []struct {
		name, reply string
		status      int
		want        string
		usage       bool
	}{
		{"permission", `{"error":{"code":403,"message":"private credential problem"}` + withUsage + `}`, 403, "provider unavailable", true},
		{"explicit refusal", `{"error":{"code":403,"message":"  Provider Refused the Request. "}` + withUsage + `}`, 403, "provider refused", true},
		{"refusal code", `{"error":{"type":"content_policy_violation","metadata":{"raw":"private"}}}`, 400, "provider refused", false},
		{"refusal reasons", `{"error":{"metadata":{"reasons":["private"]}}}`, 403, "provider refused", false},
		{"refusal finish", `{"choices":[{"message":{"content":"private"},"finish_reason":"content_filter"}]` + withUsage + `}`, 200, "provider refused", true},
		{"refusal message", `{"choices":[{"message":{"refusal":"private"}}]}`, 200, "provider refused", false},
		{"malformed choices", `{"choices":{"message":{"content":"private"}}}`, 200, "provider unavailable", false},
		{"missing message", `{"choices":[{}]}`, 200, "provider unavailable", false},
		{"malformed message", `{"choices":[{"message":"private"}]}`, 200, "provider unavailable", false},
		{"absent answer", `{"choices":[{"message":{}}]` + withUsage + `}`, 200, "", true},
		{"non-string answer", `{"choices":[{"message":{"content":["private"]}}]}`, 200, "", false},
		{"invalid envelope", `[]`, 200, "provider unavailable", false},
		{"invalid JSON", `invalid`, 200, "provider unavailable", false},
	} {
		t.Run(test.name, func(t *testing.T) {
			var events bytes.Buffer
			if err := recordCorrectionResponse(json.NewEncoder(&events), test.status, asJSONObject([]byte(test.reply))); err != nil {
				t.Fatal(err)
			}

			var want string
			if test.want != "" {
				want = `{"error":{"message":"` + test.want + `","type":"provider.api"},"type":"error"}` + "\n"
			}

			if test.usage {
				want += `{"part":{"cost":0.02,"id":"snapforge-correction-usage","messageID":"correction","tokens":{"input":7,"output":6}},"type":"step_finish"}` + "\n"
			}

			checkCorrectionEvents(t, events.String(), want)
		})
	}
}

func TestCorrectionBoundsUsageWithoutDroppingAnswer(t *testing.T) {
	reply := `{"choices":[{"message":{"content":"answer"}}],"usage":{"prompt_tokens":1.0,"completion_tokens":9007199254740992,"cost":1e99999}}`

	var events bytes.Buffer
	if err := recordCorrectionResponse(json.NewEncoder(&events), 200, asJSONObject([]byte(reply))); err != nil {
		t.Fatal(err)
	}

	want := `{"part":{"messageID":"correction","text":"answer"},"type":"text"}` + "\n" +
		`{"part":{"id":"snapforge-correction-usage","messageID":"correction","tokens":{}},"type":"step_finish"}` + "\n"
	checkCorrectionEvents(t, events.String(), want)
}

func TestCorrectionNeverFollowsRedirects(t *testing.T) {
	var targetCalls, originCalls atomic.Int32

	target := httptest.NewTLSServer(http.HandlerFunc(func(http.ResponseWriter, *http.Request) { targetCalls.Add(1) }))
	t.Cleanup(target.Close)

	origin := httptest.NewTLSServer(http.HandlerFunc(func(w http.ResponseWriter, r *http.Request) {
		originCalls.Add(1)

		if r.Method != http.MethodPost || r.URL.Path != "/api/v1/chat/completions" || r.Header.Get("Authorization") != "Bearer synthetic-key" {
			t.Error("wrong correction request")
		}

		http.Redirect(w, r, target.URL, http.StatusTemporaryRedirect)
	}))
	t.Cleanup(origin.Close)

	transport := origin.Client().Transport

	var events bytes.Buffer
	for _, base := range []string{
		origin.URL + "/api/v1/", strings.Replace(origin.URL, "https:", "http:", 1),
		origin.URL + "?query=1", origin.URL + "#anchor", strings.Replace(origin.URL, "//", "//user@", 1),
	} {
		events.Reset()

		code := sendCorrection(t.Context(), transport, base, []byte("{}"), []byte("synthetic-key"), &events)
		if code != 0 || !strings.Contains(events.String(), "provider unavailable") {
			t.Fatalf("redirect or invalid origin: code %d, events %q", code, events.String())
		}
	}

	if originCalls.Load() != 1 || targetCalls.Load() != 0 {
		t.Fatalf("redirect forwarded or unsafe URL admitted: origin=%d target=%d", originCalls.Load(), targetCalls.Load())
	}
}

func TestCorrectionBoundsReplySize(t *testing.T) {
	const (
		success = `{"choices":[{"message":{"content":"accepted"}}]}`
		limit   = 2 << 20
	)

	for _, size := range []int{limit, limit + 1} {
		server := httptest.NewTLSServer(http.HandlerFunc(func(w http.ResponseWriter, _ *http.Request) {
			_, _ = io.WriteString(w, success+strings.Repeat(" ", size-len(success)))
		}))
		t.Cleanup(server.Close)

		var events bytes.Buffer

		code := sendCorrection(t.Context(), server.Client().Transport, server.URL, []byte("{}"), []byte("synthetic-key"), &events)
		if code != 0 || strings.Contains(events.String(), "accepted") != (size == limit) ||
			strings.Contains(events.String(), "provider unavailable") != (size > limit) {
			t.Fatalf("%d-byte reply: code %d, events %q", size, code, events.String())
		}
	}
}

func TestCorrectionCancelsActiveProviderRequest(t *testing.T) {
	started := make(chan struct{})
	stopped := make(chan struct{})
	server := httptest.NewTLSServer(http.HandlerFunc(func(_ http.ResponseWriter, r *http.Request) {
		// Make the request body available and wait for the client to cancel.
		_, _ = io.Copy(io.Discard, r.Body)

		close(started)
		<-r.Context().Done()
		close(stopped)
	}))
	t.Cleanup(server.Close)

	ctx, cancel := context.WithCancel(t.Context())
	defer cancel()

	var events bytes.Buffer

	done := make(chan int, 1)
	go func() {
		done <- sendCorrection(ctx, server.Client().Transport, server.URL, []byte("{}"), []byte("synthetic-key"), &events)
	}()

	<-started
	cancel()

	if code := <-done; code != 0 || !strings.Contains(events.String(), "provider unavailable") {
		t.Fatalf("cancelled request: code %d, events %q", code, events.String())
	}

	<-stopped
}
