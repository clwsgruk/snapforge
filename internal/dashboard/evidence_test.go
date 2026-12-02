package dashboard

import (
	"errors"
	"net/http"
	"net/http/httptest"
	"sync/atomic"
	"testing"
	"testing/fstest"

	"github.com/clwsgruk/snapforge/internal/databranch"
	"github.com/clwsgruk/snapforge/internal/operation"
	"github.com/clwsgruk/snapforge/internal/snapshot"
)

func TestEvidenceUsesBoundedPublisherPathAndServesText(t *testing.T) {
	const (
		id   = "op-repair-test"
		repo = "clwsgruk/snapforge"
	)

	content := []byte("<script>example()</script>")
	digest := operation.PayloadDigest(content)
	evidence := snapshot.PublicEvidence{
		EventID: "evt-test", Member: "public/round-1-agent.log",
		Ref: operation.PublicEvidenceRef{Name: "round-1-agent.log", Kind: operation.PublicEvidenceLog, Iteration: 1, Size: len(content), Digest: digest},
	}

	var body atomic.Pointer[[]byte]
	body.Store(&content)

	var upstreamReads atomic.Int32

	server := httptest.NewServer(http.HandlerFunc(func(w http.ResponseWriter, r *http.Request) {
		upstreamReads.Add(1)

		want := "/repos/" + repo + "/contents/" + operation.EvidencePath(id, evidence.EventID, "public/round-1-agent.log")
		if r.URL.Path != want || r.URL.Query().Get("ref") != firstSHA {
			t.Errorf("unbound evidence request: %s", r.URL)
		}

		_, _ = w.Write(*body.Load())
	}))
	defer server.Close()

	source := NewSource(staticClient(t, server.URL), SourceOptions{Repository: repo})
	source.cached = &databranch.Revision{SHA: firstSHA, Trusted: true, Dashboard: snapshot.Dashboard{
		Operations: []snapshot.Operation{{ID: id, Kind: operation.KindRepair, PublicEvidence: []snapshot.PublicEvidence{evidence}}},
	}}

	handler := newBranchHandler(BranchHandlerOptions{Evidence: source.Evidence, AllowedHosts: []string{"example.com"}}, fstest.MapFS{})
	url := "/api/v1/evidence/" + id + "/" + digest
	response := httptest.NewRecorder()
	handler.ServeHTTP(response, httptest.NewRequest(http.MethodGet, url, nil))

	if response.Code != http.StatusOK || response.Body.String() != string(content) ||
		response.Header().Get("Content-Type") != "text/plain; charset=utf-8" || response.Header().Get("X-Content-Type-Options") != "nosniff" {
		t.Fatalf("evidence not returned as verified plain text: %+v", response.Result())
	}

	changed := append([]byte{}, content...)
	changed[1] = 'X'
	body.Store(&changed)

	if _, err := source.Evidence(t.Context(), id, digest); !errors.Is(err, errEvidenceChanged) {
		t.Fatalf("same-sized changed evidence returned %v", err)
	}

	oversized := append(append([]byte{}, changed...), 'X')
	body.Store(&oversized)

	if _, err := source.Evidence(t.Context(), id, digest); err == nil {
		t.Fatal("oversized evidence was accepted")
	}

	source.cached.Dashboard.Operations[0].PublicEvidence[0].Member = "public/../round-1-agent.log"
	if _, err := source.Evidence(t.Context(), id, digest); !errors.Is(err, errEvidenceMissing) {
		t.Fatalf("unbound path returned %v", err)
	}

	if reads := upstreamReads.Load(); reads != 3 {
		t.Errorf("unexpected upstream read count: %d", reads)
	}
}
