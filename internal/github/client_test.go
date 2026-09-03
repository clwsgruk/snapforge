package github

import (
	"archive/zip"
	"bytes"
	"io"
	"net/http"
	"net/http/httptest"
	"strings"
	"testing"

	"github.com/cli/go-gh/v2/pkg/api"
)

func TestGetDecodesTypedResponse(t *testing.T) {
	server := httptest.NewServer(http.HandlerFunc(func(writer http.ResponseWriter, request *http.Request) {
		if request.Method != http.MethodGet || request.URL.Path != "/repos/example" {
			t.Fatalf("request=%s %s", request.Method, request.URL.Path)
		}
		writer.Header().Set("Content-Type", "application/json")
		if _, err := io.WriteString(writer, `{"archived":false,"name":"example"}`); err != nil {
			t.Errorf("write response: %v", err)
		}
	}))
	defer server.Close()

	rest, err := api.NewRESTClient(api.ClientOptions{Host: "github.com", AuthToken: "test", Transport: server.Client().Transport})
	if err != nil {
		t.Fatalf("NewRESTClient() failed: %v", err)
	}
	client := &Client{rest: rest}
	var target struct {
		Name string `json:"name"`
	}
	if err := client.Get(t.Context(), server.URL+"/repos/example", &target); err != nil {
		t.Fatalf("Get() failed: %v", err)
	}
	if target.Name != "example" {
		t.Fatalf("target=%#v", target)
	}
}

func TestGetRejectsMalformedJSON(t *testing.T) {
	server := httptest.NewServer(http.HandlerFunc(func(writer http.ResponseWriter, _ *http.Request) {
		if _, err := io.WriteString(writer, "{"); err != nil {
			t.Errorf("write response: %v", err)
		}
	}))
	defer server.Close()
	rest, err := api.NewRESTClient(api.ClientOptions{Host: "github.com", AuthToken: "test", Transport: server.Client().Transport})
	if err != nil {
		t.Fatalf("NewRESTClient() failed: %v", err)
	}
	err = (&Client{rest: rest}).Get(t.Context(), server.URL, &struct{}{})
	if err == nil || !strings.Contains(err.Error(), "unexpected end") {
		t.Fatalf("err=%v", err)
	}
}

func TestDoAcceptsSuccessfulEmptyResponse(t *testing.T) {
	server := httptest.NewServer(http.HandlerFunc(func(writer http.ResponseWriter, request *http.Request) {
		if request.Method != http.MethodPost {
			t.Fatalf("method=%s", request.Method)
		}
		body, err := io.ReadAll(request.Body)
		if err != nil {
			t.Errorf("read request body: %v", err)
			return
		}
		if string(body) != `{"body":"hello"}` {
			t.Fatalf("body=%s", body)
		}
		writer.WriteHeader(http.StatusCreated)
	}))
	defer server.Close()
	rest, err := api.NewRESTClient(api.ClientOptions{Host: "github.com", AuthToken: "test", Transport: server.Client().Transport})
	if err != nil {
		t.Fatalf("NewRESTClient() failed: %v", err)
	}
	if err := (&Client{rest: rest}).Do(t.Context(), http.MethodPost, server.URL, map[string]string{"body": "hello"}); err != nil {
		t.Fatalf("Do() failed: %v", err)
	}
}

func TestFailedRunLogPathSelectsAttempt(t *testing.T) {
	path := failedRunLogPath("snapcrafters/sublime-text", "31590168357", "2")
	want := "repos/snapcrafters/sublime-text/actions/runs/31590168357/attempts/2/logs"
	if path != want {
		t.Fatalf("failedRunLogPath() = %q, want %q", path, want)
	}
}

func TestFailedRunLogContentsExpandsArchive(t *testing.T) {
	var archive bytes.Buffer
	writer := zip.NewWriter(&archive)
	entry, err := writer.Create("release-arm64.txt")
	if err != nil {
		t.Fatalf("Create() failed: %v", err)
	}
	diagnostic := "Base 'core20' is not supported by this version of Snapcraft."
	if _, err := io.WriteString(entry, diagnostic); err != nil {
		t.Fatalf("WriteString() failed: %v", err)
	}
	if err := writer.Close(); err != nil {
		t.Fatalf("Close() failed: %v", err)
	}
	contents, err := failedRunLogContents(&archive)
	if err != nil || !strings.Contains(contents, diagnostic) {
		t.Fatalf("failedRunLogContents() = %q, %v, want diagnostic", contents, err)
	}
}
