package github

import (
	"errors"
	"io"
	"net/http"
	"net/http/httptest"
	"net/url"
	"testing"
)

// serverTransport sends requests addressed to GitHub to a local test server.
type serverTransport struct{ target *url.URL }

func (tr serverTransport) RoundTrip(request *http.Request) (*http.Response, error) {
	redirected := request.Clone(request.Context())
	redirected.URL.Scheme = tr.target.Scheme
	redirected.URL.Host = tr.target.Host
	redirected.Host = tr.target.Host

	return http.DefaultTransport.RoundTrip(redirected)
}

type tokenRequest struct {
	path, authorization, accept string
}

func newTokenTestServer(t *testing.T, handler func(http.ResponseWriter, *http.Request)) (*httptest.Server, <-chan tokenRequest) {
	t.Helper()

	requests := make(chan tokenRequest, 1)
	server := httptest.NewServer(http.HandlerFunc(func(writer http.ResponseWriter, request *http.Request) {
		select {
		case requests <- tokenRequest{
			path:          request.URL.RequestURI(),
			authorization: request.Header.Get("Authorization"),
			accept:        request.Header.Get("Accept"),
		}:
		default:
		}

		handler(writer, request)
	}))
	t.Cleanup(server.Close)

	return server, requests
}

func newTokenTestClient(t *testing.T, server *httptest.Server, host string) *Client {
	t.Helper()

	target, err := url.Parse(server.URL)
	if err != nil {
		t.Fatalf("parse test server URL: %v", err)
	}

	client, err := NewWithToken(Options{AuthToken: "installation-token", Host: host, Transport: serverTransport{target: target}})
	if err != nil {
		t.Fatalf("NewWithToken(): %v", err)
	}

	return client
}

func TestNewWithTokenRequiresToken(t *testing.T) {
	t.Parallel()

	_, err := NewWithToken(Options{})
	if !errors.Is(err, errMissingToken) {
		t.Fatalf("NewWithToken() error = %v, want %v", err, errMissingToken)
	}
}

func TestNewWithTokenAuthenticatesWithTheExplicitToken(t *testing.T) {
	// The ambient gh token must not replace the explicit one.
	t.Setenv("GH_TOKEN", "ambient-token")
	t.Setenv("GITHUB_TOKEN", "ambient-token")
	t.Setenv("GH_CONFIG_DIR", t.TempDir())

	server, requests := newTokenTestServer(t, func(writer http.ResponseWriter, _ *http.Request) {
		writer.Header().Set("Content-Type", "application/json")
		_, _ = io.WriteString(writer, `{"full_name":"clwsgruk/snapforge"}`) // A failed write fails the decode below.
	})
	client := newTokenTestClient(t, server, "")

	var repository struct {
		FullName string `json:"full_name"`
	}

	err := client.Get(t.Context(), "repos/clwsgruk/snapforge", &repository)
	if err != nil {
		t.Fatalf("Get(): %v", err)
	}

	if repository.FullName != "clwsgruk/snapforge" {
		t.Errorf("full_name = %q, want clwsgruk/snapforge", repository.FullName)
	}

	request := <-requests
	if request.authorization != "token installation-token" {
		t.Errorf("Authorization = %q, want the explicit token", request.authorization)
	}

	if request.path != "/repos/clwsgruk/snapforge" {
		t.Errorf("path = %q, want /repos/clwsgruk/snapforge", request.path)
	}
}

func TestNewWithTokenSelectsTheAPIBase(t *testing.T) {
	t.Parallel()

	tests := []struct {
		name, host, want string
	}{
		{name: "GitHub default", want: "https://api.github.com/"},
		{name: "explicit GitHub", host: "github.com", want: "https://api.github.com/"},
		{name: "enterprise server", host: "github.example.com", want: "https://github.example.com/api/v3/"},
	}
	for _, tc := range tests {
		t.Run(tc.name, func(t *testing.T) {
			t.Parallel()

			client, err := NewWithToken(Options{AuthToken: "token", Host: tc.host})
			if err != nil {
				t.Fatalf("NewWithToken(): %v", err)
			}

			if client.baseURL != tc.want {
				t.Errorf("baseURL = %q, want %q", client.baseURL, tc.want)
			}
		})
	}
}
