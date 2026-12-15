package github

import (
	"encoding/json"
	"errors"
	"io"
	"net/http"
	"reflect"
	"testing"

	"github.com/cli/go-gh/v2/pkg/api"
)

func TestOperatorWorkflows(t *testing.T) {
	const (
		repo     = "owner/controller"
		rerun    = "/repos/owner/controller/actions/runs/42/rerun-failed-jobs"
		dispatch = "/repos/owner/controller/actions/workflows/monitor.yml/dispatches"
	)

	server, requests := newTokenTestServer(t, func(w http.ResponseWriter, r *http.Request) {
		data, err := io.ReadAll(r.Body)
		if r.Method != http.MethodPost || err != nil {
			t.Errorf("want POST, got %s, read error %v", r.Method, err)
		}

		switch r.URL.RequestURI() {
		case dispatch:
			var got map[string]any

			want := map[string]any{"ref": "main", "inputs": map[string]any{"actor": "operator", "request_id": "req-1"}}
			if err := json.Unmarshal(data, &got); err != nil || !reflect.DeepEqual(got, want) {
				t.Errorf("dispatch body = %s", data)
			}
		case rerun:
			if len(data) != 0 {
				t.Errorf("rerun body = %s", data)
			}
		default:
			t.Errorf("unexpected route %s", r.URL)
		}

		w.WriteHeader(http.StatusNoContent)
	})

	client := newTokenTestClient(t, server, "")
	if err := client.DispatchWorkflow(t.Context(), repo, "monitor.yml", "main", map[string]string{"actor": "operator", "request_id": "req-1"}); err != nil {
		t.Fatal(err)
	}

	if len(requests) != 1 || (<-requests).path != dispatch {
		t.Fatal("missing workflow dispatch")
	}

	if err := client.RerunFailedJobs(t.Context(), repo, 42); err != nil {
		t.Fatal(err)
	}

	if len(requests) != 1 || (<-requests).path != rerun {
		t.Fatal("missing failed job rerun")
	}
}

func TestDispatchPreservesGitHubFailure(t *testing.T) {
	server, _ := newTokenTestServer(t, func(w http.ResponseWriter, _ *http.Request) { w.WriteHeader(http.StatusForbidden) })
	err := newTokenTestClient(t, server, "").DispatchWorkflow(t.Context(), "owner/controller", "monitor.yml", "main", nil)

	var failure *api.HTTPError
	if !errors.As(err, &failure) || failure.StatusCode != http.StatusForbidden {
		t.Fatalf("dispatch error = %v", err)
	}
}
