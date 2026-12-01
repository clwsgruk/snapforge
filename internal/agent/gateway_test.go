package agent

import (
	"io"
	"net/http"
	"net/http/httptest"
	"strings"
	"testing"

	"hegel.dev/go/hegel"
)

type testAgentTransport func(*http.Request) (*http.Response, error)

func (f testAgentTransport) RoundTrip(request *http.Request) (*http.Response, error) {
	return f(request)
}

func TestAgentGatewayConfinesAuthorizationToProviderRoutes(t *testing.T) {
	hegel.Test(t, func(ht *hegel.T) {
		credential := hegel.Draw(ht, hegel.FromRegex(`[a-zA-Z0-9]{16,32}`, true))
		route := hegel.Draw(ht, hegel.SampledFrom([]string{
			"/api/v1/chat/completions", "/api/v1/models", "/api/v1/key", "/api/v1/chat/completions?query=value", "/health",
		}))
		method := hegel.Draw(ht, hegel.SampledFrom([]string{http.MethodGet, http.MethodPost, http.MethodConnect}))
		allowed := route == "/api/v1/chat/completions" && method == http.MethodPost ||
			route == "/api/v1/models" && method == http.MethodGet
		forwarded := false
		transport := testAgentTransport(func(request *http.Request) (*http.Response, error) {
			forwarded = true

			if request.URL.Scheme != "https" || request.Host != "openrouter.ai" || request.URL.Host != "openrouter.ai" ||
				request.Header.Get("Authorization") != "Bearer "+credential || request.Header.Get("Cookie") != "" {
				ht.Fatal("incorrect upstream request binding")
			}

			return &http.Response{StatusCode: http.StatusOK, Body: io.NopCloser(strings.NewReader("{}"))}, nil
		})
		request := httptest.NewRequest(method, "http://gateway"+route, strings.NewReader("{}"))
		request.Header.Set("Authorization", "Bearer caller-value")
		request.Header.Set("Cookie", "caller=ignored")

		writer := httptest.NewRecorder()
		agentGateway(credential, transport).ServeHTTP(writer, request)

		if allowed != forwarded || strings.Contains(writer.Body.String(), credential) {
			ht.Fatal("gateway crossed the provider authorization boundary")
		}
	}, hegel.WithTestCases(40))
}
