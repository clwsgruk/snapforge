package github

import (
	"context"
	"encoding/json"
	"errors"
	"io"
	"net/http"
	"net/http/httptest"
	"net/url"
	"os"
	"path/filepath"
	"sync/atomic"
	"testing"
	"time"

	"github.com/cli/go-gh/v2/pkg/api"
	"github.com/clwsgruk/snapforge/internal/operation"
	collection "github.com/clwsgruk/snapforge/internal/scan"
)

type numericLocalTransport struct {
	endpoint  *url.URL
	transport http.RoundTripper
}

func (n *numericLocalTransport) RoundTrip(request *http.Request) (*http.Response, error) {
	local := request.Clone(request.Context())
	local.URL.Scheme = n.endpoint.Scheme
	local.URL.Host = n.endpoint.Host

	return n.transport.RoundTrip(local)
}

func numericRESTClient(t *testing.T, handler http.Handler) *api.RESTClient {
	t.Helper()

	server := httptest.NewServer(handler)
	t.Cleanup(server.Close)

	endpoint, err := url.Parse(server.URL)
	if err != nil {
		t.Fatalf("parse local server URL: %v", err)
	}

	rest, err := api.NewRESTClient(api.ClientOptions{
		Host: "github.com", AuthToken: "test",
		Transport: &numericLocalTransport{endpoint: endpoint, transport: server.Client().Transport},
	})
	if err != nil {
		t.Fatalf("create REST client: %v", err)
	}

	return rest
}

func TestGetPreservesDynamicNumericIdentity(t *testing.T) {
	rest := numericRESTClient(t, http.HandlerFunc(func(writer http.ResponseWriter, _ *http.Request) {
		_, _ = io.WriteString(writer, `{"id":9007199254740993,"nested":{"maximum":9223372036854775807}}`)
	}))

	var target map[string]any
	if err := (&Client{rest: rest}).Get(t.Context(), "repos/example", &target); err != nil {
		t.Fatalf("get numeric response: %v", err)
	}

	encoded, err := json.Marshal(target)
	if err != nil {
		t.Fatalf("encode response: %v", err)
	}

	if got, want := string(encoded), `{"id":9007199254740993,"nested":{"maximum":9223372036854775807}}`; got != want {
		t.Errorf("dynamic JSON = %s, want %s", got, want)
	}
}

func TestScanPreservesLargeRunAndJobIDsThroughGitHubAdapter(t *testing.T) {
	const (
		runID      = 9007199254740993
		workflowID = 9007199254740995
		jobID      = "9007199254740997"
		head       = "0123456789abcdef0123456789abcdef01234567"
	)

	var exactJobLog atomic.Bool

	rest := numericRESTClient(t, http.HandlerFunc(func(writer http.ResponseWriter, request *http.Request) {
		writer.Header().Set("Content-Type", "application/json")

		var body string

		switch request.URL.RequestURI() {
		case "/repos/snapcrafters/example":
			body = `{"archived":false}`
		case "/repos/snapcrafters/example/actions/workflows?per_page=100":
			body = `{"workflows":[{"id":9007199254740995,"name":"Release to Candidate","path":".github/workflows/release-to-candidate.yml","state":"active"}]}`
		case "/repos/snapcrafters/example/issues?state=open&labels=testing&per_page=100", "/repos/snapcrafters/example/pulls?state=open&per_page=100":
			body = `[]`
		case "/repos/snapcrafters/example/actions/runs?per_page=20", "/repos/snapcrafters/example/actions/workflows/9007199254740995/runs?per_page=10":
			body = `{"workflow_runs":[{"id":9007199254740993,"workflow_id":9007199254740995,"run_attempt":2,"status":"completed","conclusion":"failure","name":"Release to Candidate","path":".github/workflows/release-to-candidate.yml","head_sha":"` + head + `","created_at":"2026-09-18T00:00:00Z"}]}`
		case "/repos/snapcrafters/example/actions/runs/9007199254740993/attempts/2/jobs?per_page=100":
			body = `{"jobs":[{"id":9007199254740997,"conclusion":"failure","check_run_url":"https://api.github.com/check-runs/9007199254740997"}]}`
		case "/repos/snapcrafters/example/check-runs/9007199254740997/annotations?per_page=20":
			body = `[]`
		case "/repos/snapcrafters/example/actions/jobs/" + jobID + "/logs":
			exactJobLog.Store(true)

			body = "build failed"
		default:
			t.Errorf("unexpected request %s", request.URL.RequestURI())
			writer.WriteHeader(http.StatusNotFound)

			body = `{"message":"unexpected fixture request"}`
		}

		_, _ = io.WriteString(writer, body)
	}))

	dir := t.TempDir()
	inventory, output := filepath.Join(dir, "inventory.json"), filepath.Join(dir, "result")
	now := func() time.Time { return time.Date(2026, 9, 18, 0, 0, 0, 0, time.UTC) }

	request := collection.DiscoverRequest{ScanID: "scan-1"}
	if err := collection.PinInventory(t.Context(), request, 1, "", inventory, func() (collection.InventoryReader, error) {
		return numericInventory("org: snapcrafters\nrepos:\n  - name: example\n"), nil
	}, now); err != nil {
		t.Fatalf("pin inventory fixture: %v", err)
	}

	job := collection.ObserveJob{
		Run:       operation.Run{Repository: "clwsgruk/snapforge", Workflow: operation.MonitorWorkflow, ID: 1, Attempt: 1},
		Inventory: inventory, OutputDir: output, PinOutcome: operation.StepSuccess,
	}
	if err := job.RunJob(t.Context(), func() (collection.Gateway, error) { return &Client{rest: rest}, nil }, now); err != nil {
		t.Fatalf("collect exact run: %v", err)
	}

	data, err := os.ReadFile(filepath.Join(output, "envelope.json"))
	if err != nil {
		t.Fatal(err)
	}

	event, err := operation.Decode(data)
	if err != nil || event.Outcome != operation.OutcomeCompleted || event.ScanResult == nil || len(event.ScanResult.Repositories) != 1 {
		t.Fatalf("unexpected scan coverage: %+v, error %v", event, err)
	}

	ref := event.ScanResult.Repositories[0]

	data, err = os.ReadFile(filepath.Join(output, ref.Path()))
	if err != nil {
		t.Fatal(err)
	}

	result, err := operation.DecodeScanRepository(data, ref)
	if err != nil || result.Observation == nil || len(result.Observation.FailedRuns) != 1 {
		t.Fatalf("unexpected observation: %+v, error %v", result, err)
	}

	run := result.Observation.FailedRuns[0]
	if run.ID != runID || run.WorkflowID != workflowID || run.Attempt != 2 || !exactJobLog.Load() {
		t.Fatalf("numeric identities changed: run=%+v, exact job log read=%t", run, exactJobLog.Load())
	}
}

type numericInventory string

func (i numericInventory) RawContents(context.Context, string, string, string) ([]byte, error) {
	return []byte(i), nil
}

func TestGetDecodesResponse(t *testing.T) {
	for _, tc := range []struct {
		name    string
		body    string
		status  int
		wantErr bool
		wantID  int64
	}{
		{name: "typed identity", body: `{"id":9007199254740993}`, status: 200, wantID: 9007199254740993},
		{name: "no content", status: 204, wantID: 7},
		{name: "reset content", status: 205, wantID: 7},
		{name: "empty success", status: 200, wantErr: true},
		{name: "malformed body", body: `{"id":1,`, status: 200, wantErr: true},
		{name: "trailing value", body: `{"id":1} {}`, status: 200, wantErr: true},
		{name: "projection error", body: `{"id":"wrong"}`, status: 200, wantErr: true},
		{name: "HTTP error", body: `{"message":"not found"}`, status: 404, wantErr: true},
	} {
		t.Run(tc.name, func(t *testing.T) {
			rest := numericRESTClient(t, http.HandlerFunc(func(writer http.ResponseWriter, _ *http.Request) {
				writer.Header().Set("Content-Type", "application/json")
				writer.WriteHeader(tc.status)
				_, _ = io.WriteString(writer, tc.body)
			}))
			target := struct {
				ID int64 `json:"id"`
			}{ID: 7}

			err := (&Client{rest: rest}).Get(t.Context(), "repos/example", &target)
			if (err != nil) != tc.wantErr {
				t.Fatalf("get error = %v, want error %t", err, tc.wantErr)
			}

			if !tc.wantErr && target.ID != tc.wantID {
				t.Errorf("response ID = %d, want %d", target.ID, tc.wantID)
			}
		})
	}
}

func TestGetRetainsCanceledRequestError(t *testing.T) {
	rest := numericRESTClient(t, http.HandlerFunc(func(http.ResponseWriter, *http.Request) {}))
	ctx, cancel := context.WithCancel(t.Context())
	cancel()

	err := (&Client{rest: rest}).Get(ctx, "repos/example", &struct{}{})
	if !errors.Is(err, context.Canceled) {
		t.Fatalf("error = %v, want canceled request", err)
	}
}

func TestGetPreservesOpaqueNumericMetadata(t *testing.T) {
	rest := numericRESTClient(t, http.HandlerFunc(func(writer http.ResponseWriter, _ *http.Request) {
		_, _ = io.WriteString(writer, `{"value":1e400}`)
	}))

	var target map[string]any
	if err := (&Client{rest: rest}).Get(t.Context(), "repos/example", &target); err != nil {
		t.Fatalf("get opaque response: %v", err)
	}

	value, ok := target["value"].(json.Number)
	if !ok || value.String() != "1e400" {
		t.Errorf("opaque value = %T %v, want Number(1e400)", target["value"], target["value"])
	}
}

type numericFailedTransport struct {
	err error
}

var errNumericTransport = errors.New("local transport failure")

func (n *numericFailedTransport) RoundTrip(*http.Request) (*http.Response, error) {
	return nil, n.err
}

func TestGetRetainsTransportError(t *testing.T) {
	want := errNumericTransport

	rest, err := api.NewRESTClient(api.ClientOptions{Host: "github.com", AuthToken: "test", Transport: &numericFailedTransport{err: want}})
	if err != nil {
		t.Fatalf("create REST client: %v", err)
	}

	if err := (&Client{rest: rest}).Get(t.Context(), "repos/example", &struct{}{}); !errors.Is(err, want) {
		t.Fatalf("get error = %v, want original transport failure", err)
	}
}
