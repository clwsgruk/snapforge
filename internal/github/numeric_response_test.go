package github

import (
	"bytes"
	"context"
	"crypto/sha256"
	"encoding/json"
	"errors"
	"fmt"
	"io"
	"net/http"
	"net/http/httptest"
	"net/url"
	"reflect"
	"strconv"
	"strings"
	"testing"

	"github.com/cli/go-gh/v2/pkg/api"
	"github.com/clwsgruk/snapforge/internal/features/collection"
	"github.com/clwsgruk/snapforge/internal/snapshot"
	"github.com/clwsgruk/snapforge/internal/state"
	"github.com/clwsgruk/snapforge/internal/telemetry"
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

func TestFreshObservationPreservesAdapterNumericIdentity(t *testing.T) {
	for _, tc := range []struct {
		name           string
		runID          int64
		workflowID     int64
		jobID          string
		attempt        int
		conclusion     string
		annotations    string
		wantLog        bool
		wantCorrection bool
		wantGolden     string
	}{
		{name: "ordinary logged failure", runID: 1, workflowID: 1, jobID: "10", attempt: 1, conclusion: "failure", annotations: "null", wantLog: true, wantGolden: "8a7a14f27224fca8b649c76f72676450a8b1886aad444f058f90c3c032c00459"},
		{name: "ordinary annotation cancellation", runID: 1, workflowID: 1, jobID: "10", attempt: 1, conclusion: "cancelled", annotations: `[{"message":"runner unavailable"}]`, wantGolden: "10cbc726fe161d6b0d53e2b03ca7c34aaee76da9953f1f19514366b692952340"},
		{name: "exact large identities", runID: 9007199254740993, workflowID: 9007199254740995, jobID: "9007199254740997", attempt: 2, conclusion: "failure", annotations: "null", wantLog: true, wantCorrection: true},
	} {
		t.Run(tc.name, func(t *testing.T) {
			runID := strconv.FormatInt(tc.runID, 10)
			workflowID := strconv.FormatInt(tc.workflowID, 10)
			jobID := tc.jobID
			attempt := strconv.Itoa(tc.attempt)
			requests := make(chan string, 16)
			overflow := make(chan struct{}, 1)
			rest := numericRESTClient(t, http.HandlerFunc(func(writer http.ResponseWriter, request *http.Request) {
				select {
				case requests <- request.URL.RequestURI():
				default:
					select {
					case overflow <- struct{}{}:
					default:
					}
				}

				writer.Header().Set("Content-Type", "application/json")

				var body string

				switch request.URL.RequestURI() {
				case "/repos/snapcrafters/example":
					body = `{"archived":false}`
				case "/repos/snapcrafters/example/actions/workflows?per_page=100":
					body = `{"workflows":[{"id":` + workflowID + `,"name":"Release to Candidate","path":".github/workflows/release-to-candidate.yml","state":"active"}]}`
				case "/repos/snapcrafters/example/issues?state=open&labels=testing&per_page=100", "/repos/snapcrafters/example/pulls?state=open&per_page=100":
					body = `[]`
				case "/repos/snapcrafters/example/actions/runs?per_page=10", "/repos/snapcrafters/example/actions/workflows/" + workflowID + "/runs?per_page=10":
					body = `{"workflow_runs":[{"id":` + runID + `,"workflow_id":` + workflowID + `,"run_attempt":` + attempt + `,"status":"completed","conclusion":"` + tc.conclusion + `","name":"Release to Candidate","path":".github/workflows/release-to-candidate.yml","head_sha":"original","created_at":"2026-09-18T00:00:00Z"}]}`
				case "/repos/snapcrafters/example/actions/runs/" + runID + "/attempts/" + attempt + "/jobs?per_page=100":
					body = `{"jobs":[{"id":` + jobID + `,"conclusion":"` + tc.conclusion + `","check_run_url":"https://api.github.com/check-runs/` + jobID + `"}]}`
				case "/repos/snapcrafters/example/check-runs/" + jobID + "/annotations?per_page=20":
					body = tc.annotations
				case "/repos/snapcrafters/example/actions/jobs/" + jobID + "/logs":
					body = "build failed"
				default:
					writer.WriteHeader(http.StatusNotFound)

					body = `{"message":"unexpected fixture request"}`
				}

				_, _ = io.WriteString(writer, body)
			}))

			store, err := state.New(t.TempDir())
			if err != nil {
				t.Fatalf("create store: %v", err)
			}

			t.Cleanup(func() {
				if err := store.Close(); err != nil {
					t.Errorf("close store: %v", err)
				}
			})

			service := collection.New(&Client{rest: rest}, store)

			ref, err := service.CollectRepository(t.Context(), collection.Options{FailedLogLines: 80, FailedAnnotationLimit: 20, RunsPerRepository: 10, WorkflowRunsPerWorkflow: 10}, "snapcrafters/example")
			if err != nil {
				t.Fatalf("collect from real adapter: %v", err)
			}

			var observation struct {
				FailedRuns []struct {
					snapshot.WorkflowRun
					Details struct {
						Complete bool                   `json:"evidence_complete"`
						Jobs     []snapshot.JobEvidence `json:"job_evidence"`
					} `json:"details"`
				} `json:"failed_runs"`
				Workflows   []snapshot.Workflow `json:"workflows"`
				Errors      []json.RawMessage   `json:"collector_errors"`
				Fingerprint string              `json:"material_fingerprint"`
			}
			if err := store.ReadDocument(t.Context(), ref, &observation); err != nil {
				t.Fatalf("read typed observation: %v", err)
			}

			if len(observation.FailedRuns) != 1 || len(observation.Workflows) != 1 || len(observation.FailedRuns[0].Details.Jobs) != 1 {
				t.Fatalf("observation shape: %+v", observation)
			}

			run := observation.FailedRuns[0]
			if run.ID != tc.runID || run.WorkflowID != tc.workflowID || run.Attempt != tc.attempt || run.HeadSHA != "original" || observation.Workflows[0].ID != tc.workflowID {
				t.Errorf("typed source coordinates changed: %+v", observation)
			}

			if job := run.Details.Jobs[0]; job.ID != jobID || !job.Complete || !run.Details.Complete {
				t.Errorf("exact complete job evidence changed: %+v", job)
			}

			if len(observation.Errors) != 0 {
				t.Errorf("collector errors: %s", observation.Errors)
			}

			var fields map[string]json.RawMessage
			if err := store.ReadDocument(t.Context(), ref, &fields); err != nil {
				t.Fatalf("read raw observation fields: %v", err)
			}

			delete(fields, "material_fingerprint")

			encoded, err := json.Marshal(fields)
			if err != nil {
				t.Fatalf("encode full fingerprint input: %v", err)
			}

			exactDigest := fmt.Sprintf("%x", sha256.Sum256(encoded))
			if observation.Fingerprint != exactDigest {
				t.Errorf("stored fingerprint = %s, want exact full-byte digest %s", observation.Fingerprint, exactDigest)
			}

			if tc.wantCorrection {
				legacyRounded := strings.ReplaceAll(string(encoded), runID, "9007199254740992")
				if roundedDigest := fmt.Sprintf("%x", sha256.Sum256([]byte(legacyRounded))); roundedDigest == observation.Fingerprint {
					t.Error("fresh exact observation retained its previously rounded fingerprint")
				}
			}

			if tc.wantGolden != "" {
				var collectedAt string
				if err := json.Unmarshal(fields["collected_at"], &collectedAt); err != nil || collectedAt == "" {
					t.Fatalf("decode collected clock: %q, error %v", collectedAt, err)
				}
				// Normalize only the wall clock to the original fixed-clock full-payload
				// golden. All produced field bytes, including nested evidence, participate.
				normalized := strings.ReplaceAll(string(encoded), collectedAt, "2026-09-18T00:00:00Z")
				if digest := fmt.Sprintf("%x", sha256.Sum256([]byte(normalized))); digest != tc.wantGolden {
					t.Errorf("normalized real-adapter digest = %s, want golden %s", digest, tc.wantGolden)
				}
			}

			if len(overflow) != 0 {
				t.Error("fixture request recording overflowed")
			}

			var observed []string
			for len(requests) != 0 {
				observed = append(observed, <-requests)
			}

			wantRequests := []string{
				"/repos/snapcrafters/example/actions/workflows/" + workflowID + "/runs?per_page=10",
				"/repos/snapcrafters/example/actions/runs/" + runID + "/attempts/" + attempt + "/jobs?per_page=100",
			}
			if tc.wantLog {
				wantRequests = append(wantRequests, "/repos/snapcrafters/example/actions/jobs/"+jobID+"/logs")
			}

			for _, want := range wantRequests {
				if !strings.Contains(strings.Join(observed, "\n"), want) {
					t.Errorf("missing immutable endpoint %q; requests %v", want, observed)
				}
			}

			if !tc.wantLog && strings.Contains(strings.Join(observed, "\n"), "/actions/jobs/") {
				t.Errorf("cancelled annotation-only job requested logs: %v", observed)
			}
		})
	}
}

type numericJSONCapture string

func (n *numericJSONCapture) UnmarshalJSON(data []byte) error {
	*n = numericJSONCapture(data)

	return nil
}

func numericResponseTarget(kind string) any {
	switch kind {
	case "nil":
		return nil
	case "typed nil":
		var target *int

		return target
	case "nonpointer":
		return 1
	case "raw":
		return new(json.RawMessage)
	case "custom":
		return new(numericJSONCapture)
	default:
		return &struct {
			ID   int64   `json:"id"`
			Rate float64 `json:"rate"`
		}{ID: 7, Rate: 0.5}
	}
}

func TestGetPreservesPinnedTargetAndErrorContract(t *testing.T) {
	for _, tc := range []struct {
		name       string
		body       string
		status     int
		targetKind string
		wantErr    bool
	}{
		{name: "typed large integer", body: `{"id":9007199254740993}`, status: 200},
		{name: "nil discard", body: `{"id":1}`, status: 200, targetKind: "nil"},
		{name: "typed nil discard", body: `{"id":1}`, status: 200, targetKind: "typed nil"},
		{name: "nonpointer discard", body: `{"id":1}`, status: 200, targetKind: "nonpointer"},
		{name: "raw bytes", body: `{ "id":9007199254740993 }`, status: 200, targetKind: "raw"},
		{name: "custom bytes", body: `{ "id":9007199254740993 }`, status: 200, targetKind: "custom"},
		{name: "null", body: `null`, status: 200},
		{name: "no content", status: 204},
		{name: "reset content", status: 205},
		{name: "empty success", status: 200, wantErr: true},
		{name: "malformed", body: `{"id":1,`, status: 200, wantErr: true},
		{name: "trailing value", body: `{"id":1} {}`, status: 200, wantErr: true},
		{name: "typed decimal", body: `{"id":1.0}`, status: 200, wantErr: true},
		{name: "typed exponent", body: `{"id":1e3}`, status: 200, wantErr: true},
		{name: "typed integer range", body: `{"id":9223372036854775808}`, status: 200, wantErr: true},
		{name: "typed float overflow", body: `{"rate":1e400}`, status: 200, wantErr: true},
		{name: "HTTP status error", body: `{"message":"not found"}`, status: 404, wantErr: true},
	} {
		t.Run(tc.name, func(t *testing.T) {
			rest := numericRESTClient(t, http.HandlerFunc(func(writer http.ResponseWriter, _ *http.Request) {
				writer.Header().Set("Content-Type", "application/json")
				writer.WriteHeader(tc.status)
				_, _ = io.WriteString(writer, tc.body)
			}))
			baseline := numericResponseTarget(tc.targetKind)
			baselineErr := rest.DoWithContext(t.Context(), http.MethodGet, "repos/example", nil, baseline)
			target := numericResponseTarget(tc.targetKind)
			metrics := telemetry.New()

			err := (&Client{rest: rest, metrics: metrics}).Get(t.Context(), "repos/example", target)
			if (err != nil) != tc.wantErr || reflect.TypeOf(err) != reflect.TypeOf(baselineErr) {
				t.Fatalf("error = %T %v, baseline = %T %v, want error %t", err, err, baselineErr, baselineErr, tc.wantErr)
			}

			if err != nil && err.Error() != baselineErr.Error() {
				t.Errorf("error = %q, want pinned %q", err, baselineErr)
			}

			baselineJSON, err := json.Marshal(baseline)
			if err != nil {
				t.Fatalf("encode pinned target: %v", err)
			}

			targetJSON, err := json.Marshal(target)
			if err != nil {
				t.Fatalf("encode projected target: %v", err)
			}

			if !bytes.Equal(targetJSON, baselineJSON) {
				t.Errorf("target JSON = %s, want pinned %s", targetJSON, baselineJSON)
			}

			result := "success"
			if tc.wantErr {
				result = "error"
			}

			response := httptest.NewRecorder()
			metrics.Handler().ServeHTTP(response, httptest.NewRequest(http.MethodGet, "/metrics", nil))

			wantCounter := `snapforge_github_requests_total{method="GET",result="` + result + `"} 1`
			if !strings.Contains(response.Body.String(), wantCounter) {
				t.Errorf("missing final-result metric %s", wantCounter)
			}

			if !strings.Contains(response.Body.String(), `snapforge_github_request_duration_seconds_count{method="GET"} 1`) {
				t.Error("GitHub duration metric must record exactly one operation")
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

func TestGetRetainsOpaqueDynamicNumericLexemes(t *testing.T) {
	for _, tc := range []struct {
		name  string
		value string
	}{
		{name: "decimal", value: "1.0"},
		{name: "exponent", value: "1e3"},
		{name: "opaque overflow", value: "1e400"},
	} {
		t.Run(tc.name, func(t *testing.T) {
			rest := numericRESTClient(t, http.HandlerFunc(func(writer http.ResponseWriter, _ *http.Request) {
				_, _ = io.WriteString(writer, `{"value":`+tc.value+`}`)
			}))

			var target map[string]any
			if err := (&Client{rest: rest}).Get(t.Context(), "repos/example", &target); err != nil {
				t.Fatalf("get opaque response: %v", err)
			}

			value, ok := target["value"].(json.Number)
			if !ok || value.String() != tc.value {
				t.Errorf("opaque value = %T %v, want Number(%s)", target["value"], target["value"], tc.value)
			}
		})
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
