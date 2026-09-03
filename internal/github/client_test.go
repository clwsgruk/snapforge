package github

import (
	"context"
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
		_, _ = io.WriteString(writer, `{"archived":false,"name":"example"}`)
	}))
	defer server.Close()

	rest, err := api.NewRESTClient(api.ClientOptions{Host: "github.com", AuthToken: "test", Transport: server.Client().Transport})
	if err != nil {
		t.Fatal(err)
	}
	client := &Client{rest: rest}
	var target struct {
		Name string `json:"name"`
	}
	if err := client.Get(context.Background(), server.URL+"/repos/example", &target); err != nil {
		t.Fatal(err)
	}
	if target.Name != "example" {
		t.Fatalf("target=%#v", target)
	}
}

func TestGetRejectsMalformedJSON(t *testing.T) {
	server := httptest.NewServer(http.HandlerFunc(func(writer http.ResponseWriter, _ *http.Request) {
		_, _ = io.WriteString(writer, "{")
	}))
	defer server.Close()
	rest, err := api.NewRESTClient(api.ClientOptions{Host: "github.com", AuthToken: "test", Transport: server.Client().Transport})
	if err != nil {
		t.Fatal(err)
	}
	err = (&Client{rest: rest}).Get(context.Background(), server.URL, &struct{}{})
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
			t.Fatal(err)
		}
		if string(body) != `{"body":"hello"}` {
			t.Fatalf("body=%s", body)
		}
		writer.WriteHeader(http.StatusCreated)
	}))
	defer server.Close()
	rest, err := api.NewRESTClient(api.ClientOptions{Host: "github.com", AuthToken: "test", Transport: server.Client().Transport})
	if err != nil {
		t.Fatal(err)
	}
	if err := (&Client{rest: rest}).Do(context.Background(), http.MethodPost, server.URL, map[string]string{"body": "hello"}); err != nil {
		t.Fatal(err)
	}
}
