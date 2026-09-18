package github

import (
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

		_, writeStringErr := io.WriteString(writer, `{"archived":false,"name":"example"}`)
		if writeStringErr != nil {
			t.Errorf("write response: %v", writeStringErr)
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

	getErr := client.Get(t.Context(), server.URL+"/repos/example", &target)
	if getErr != nil {
		t.Fatalf("Get() failed: %v", getErr)
	}

	if target.Name != "example" {
		t.Fatalf("target=%#v", target)
	}
}

func TestGetRejectsMalformedJSON(t *testing.T) {
	server := httptest.NewServer(http.HandlerFunc(func(writer http.ResponseWriter, _ *http.Request) {
		_, writeStringErr := io.WriteString(writer, "{")
		if writeStringErr != nil {
			t.Errorf("write response: %v", writeStringErr)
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

	doErr := (&Client{rest: rest}).Do(t.Context(), http.MethodPost, server.URL, map[string]string{"body": "hello"})
	if doErr != nil {
		t.Fatalf("Do() failed: %v", doErr)
	}
}

func TestJobLogPathSelectsImmutableJob(t *testing.T) {
	path := jobLogPath("snapcrafters/audacity", "101288812850")

	want := "repos/snapcrafters/audacity/actions/jobs/101288812850/logs"
	if path != want {
		t.Fatalf("jobLogPath() = %q, want %q", path, want)
	}
}

func TestJobLogContentsReadsPlainText(t *testing.T) {
	diagnostic := "snapcraft internal error: ServerError()\n"

	contents, err := jobLogContents(strings.NewReader(diagnostic))
	if err != nil || contents != diagnostic {
		t.Fatalf("jobLogContents() = %q, %v, want diagnostic", contents, err)
	}
}
