package github

import (
	"errors"
	"io"
	"net/http"
	"net/http/httptest"
	"strings"
	"testing"
	"time"

	"github.com/cli/go-gh/v2/pkg/api"
)

func TestGetDecodesTypedResponse(t *testing.T) {
	observations := make(chan requestObservation, 1)

	server := httptest.NewServer(http.HandlerFunc(func(writer http.ResponseWriter, request *http.Request) {
		writer.Header().Set("Content-Type", "application/json")

		_, writeStringErr := io.WriteString(writer, `{"archived":false,"name":"example"}`)
		select {
		case observations <- requestObservation{method: request.Method, path: request.URL.Path, writeErr: writeStringErr}:
		default:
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

	observation := receiveRequest(t, observations)
	if observation.method != http.MethodGet {
		t.Errorf("method = %q, want GET", observation.method)
	}

	if observation.path != "/repos/example" {
		t.Errorf("path = %q, want /repos/example", observation.path)
	}

	if observation.writeErr != nil {
		t.Errorf("write response: %v", observation.writeErr)
	}
}

func TestGetRejectsMalformedJSON(t *testing.T) {
	observations := make(chan requestObservation, 1)

	server := httptest.NewServer(http.HandlerFunc(func(writer http.ResponseWriter, _ *http.Request) {
		_, writeStringErr := io.WriteString(writer, "{")
		select {
		case observations <- requestObservation{writeErr: writeStringErr}:
		default:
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

	observation := receiveRequest(t, observations)
	if observation.writeErr != nil {
		t.Errorf("write response: %v", observation.writeErr)
	}
}

func TestDoAcceptsSuccessfulEmptyResponse(t *testing.T) {
	observations := make(chan requestObservation, 1)

	server := httptest.NewServer(http.HandlerFunc(func(writer http.ResponseWriter, request *http.Request) {
		body, err := io.ReadAll(request.Body)

		writer.WriteHeader(http.StatusCreated)

		select {
		case observations <- requestObservation{method: request.Method, body: string(body), readErr: err}:
		default:
		}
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

	observation := receiveRequest(t, observations)
	if observation.readErr != nil {
		t.Fatalf("read request body: %v", observation.readErr)
	}

	if observation.method != http.MethodPost {
		t.Errorf("method = %q, want POST", observation.method)
	}

	if observation.body != `{"body":"hello"}` {
		t.Errorf("body = %q, want hello JSON", observation.body)
	}
}

type requestObservation struct {
	method, path, body string
	readErr, writeErr  error
}

func receiveRequest(t *testing.T, observations <-chan requestObservation) requestObservation {
	t.Helper()

	select {
	case observation := <-observations:
		return observation
	case <-time.After(5 * time.Second):
		t.Fatal("HTTP handler did not report its request")

		return requestObservation{}
	}
}

type repeatedLogReader struct{ remaining int64 }

func (r *repeatedLogReader) Read(buffer []byte) (int, error) {
	if r.remaining == 0 {
		return 0, io.EOF
	}

	n := min(int64(len(buffer)), r.remaining)
	for i := range int(n) {
		buffer[i] = 'x'
	}

	r.remaining -= n

	return int(n), nil
}

type failingLogReader struct{ err error }

func (r failingLogReader) Read([]byte) (int, error) { return 0, r.err }

func TestJobLogContentsBoundaries(t *testing.T) {
	readErr := io.ErrUnexpectedEOF
	for _, test := range []struct {
		name       string
		reader     io.Reader
		wantLength int
		wantErr    error
	}{
		{name: "empty", reader: strings.NewReader("")},
		{name: "at limit", reader: &repeatedLogReader{remaining: jobLogSizeLimit}, wantLength: jobLogSizeLimit},
		{name: "above limit", reader: &repeatedLogReader{remaining: jobLogSizeLimit + 1}, wantErr: errJobLogTooLarge},
		{name: "reader error", reader: failingLogReader{err: readErr}, wantErr: readErr},
	} {
		t.Run(test.name, func(t *testing.T) {
			contents, err := jobLogContents(test.reader)
			if !errors.Is(err, test.wantErr) {
				t.Fatalf("jobLogContents() error = %v, want %v", err, test.wantErr)
			}

			if len(contents) != test.wantLength {
				t.Errorf("log length = %d, want %d", len(contents), test.wantLength)
			}
		})
	}
}

type responseTransport struct {
	status int
	body   string
}

func (tr responseTransport) RoundTrip(request *http.Request) (*http.Response, error) {
	return &http.Response{
		StatusCode: tr.status,
		Header:     http.Header{"Content-Type": []string{"application/json"}},
		Body:       io.NopCloser(strings.NewReader(tr.body)),
		Request:    request,
	}, nil
}

func TestJobLogHTTPStatusContract(t *testing.T) {
	for _, test := range []struct {
		name      string
		status    int
		body      string
		wantLog   string
		wantError bool
	}{
		{name: "success", status: http.StatusOK, body: "job output", wantLog: "job output"},
		{name: "empty success", status: http.StatusNoContent},
		{name: "not found", status: http.StatusNotFound, body: `{"message":"Not Found"}`, wantError: true},
		{name: "server failure", status: http.StatusInternalServerError, body: `{"message":"server failure"}`, wantError: true},
	} {
		t.Run(test.name, func(t *testing.T) {
			rest, err := api.NewRESTClient(api.ClientOptions{Host: "github.com", AuthToken: "test", Transport: responseTransport{status: test.status, body: test.body}})
			if err != nil {
				t.Fatalf("NewRESTClient(): %v", err)
			}

			log, err := (&Client{rest: rest}).JobLog(t.Context(), "example/project", "123")
			if test.wantError {
				var apiErr *api.HTTPError
				if !errors.As(err, &apiErr) {
					t.Fatalf("JobLog() error = %v, want API HTTPError", err)
				}

				if apiErr.StatusCode != test.status {
					t.Errorf("HTTPError status = %d, want %d", apiErr.StatusCode, test.status)
				}
			} else if err != nil {
				t.Fatalf("JobLog(): %v", err)
			}

			if log != test.wantLog {
				t.Errorf("log = %q, want %q", log, test.wantLog)
			}
		})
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
