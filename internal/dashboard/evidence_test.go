package dashboard

import (
	"bytes"
	"errors"
	"net/http"
	"net/http/httptest"
	"os"
	"strings"
	"sync/atomic"
	"testing"
	"testing/fstest"

	"github.com/clwsgruk/snapforge/internal/databranch"
	"github.com/clwsgruk/snapforge/internal/operation"
)

func TestEvidenceUsesBoundedPublisherPathAndServesText(t *testing.T) {
	for _, kind := range []operation.Kind{operation.KindRepair, operation.KindClassify} {
		t.Run(string(kind), func(t *testing.T) { checkEvidenceRead(t, kind) })
	}
}

func checkEvidenceRead(t *testing.T, kind operation.Kind) {
	t.Helper()

	const repo = "clwsgruk/snapforge"

	id := "op-" + string(kind) + "-test"

	name, iteration := "round-1-agent.log", 1
	if kind == operation.KindClassify {
		name, iteration = "job-42-activity.log", 0
	}

	content := []byte("<script>example()</script>")
	digest := operation.PayloadDigest(content)
	evidence := databranch.PublicEvidence{
		EventID: "evt-test", Member: "public/" + name,
		Ref: operation.PublicEvidenceRef{Name: name, Kind: operation.PublicEvidenceLog, Iteration: iteration, Size: len(content), Digest: digest},
	}

	var body atomic.Pointer[[]byte]
	body.Store(&content)

	var upstreamReads atomic.Int32

	server := httptest.NewServer(http.HandlerFunc(func(w http.ResponseWriter, r *http.Request) {
		upstreamReads.Add(1)

		want := "/repos/" + repo + "/contents/" + databranch.EvidencePath(id, evidence.EventID, "public/"+name)
		if r.URL.Path != want || r.URL.Query().Get("ref") != firstSHA {
			t.Errorf("unbound evidence request: %s", r.URL)
		}

		_, _ = w.Write(*body.Load())
	}))
	defer server.Close()

	source := NewSource(staticClient(t, server.URL), SourceOptions{Repository: repo})
	source.cached = &databranch.Revision{SHA: firstSHA, Trusted: true, Dashboard: databranch.Dashboard{
		Operations: []databranch.Operation{{ID: id, Kind: kind, PublicEvidence: []databranch.PublicEvidence{evidence}}},
	}}

	handler := newBranchHandler(BranchHandlerOptions{Evidence: source.Evidence, AllowedHosts: []string{"example.com"}}, fstest.MapFS{})
	url := "/api/v1/evidence/" + id + "/" + digest + "?revision=" + firstSHA
	response := httptest.NewRecorder()
	handler.ServeHTTP(response, httptest.NewRequest(http.MethodGet, url, nil))

	if response.Code != http.StatusOK || response.Body.String() != string(content) ||
		response.Header().Get("Content-Type") != "text/plain; charset=utf-8" || response.Header().Get("X-Content-Type-Options") != "nosniff" {
		t.Fatalf("evidence not returned as verified plain text: %+v", response.Result())
	}

	changed := append([]byte{}, content...)
	changed[1] = 'X'
	body.Store(&changed)

	if _, err := source.Evidence(t.Context(), id, digest, firstSHA); !errors.Is(err, errEvidenceChanged) {
		t.Fatalf("same-sized changed evidence returned %v", err)
	}

	oversized := append(append([]byte{}, changed...), 'X')
	body.Store(&oversized)

	if _, err := source.Evidence(t.Context(), id, digest, firstSHA); err == nil {
		t.Fatal("oversized evidence was accepted")
	}

	source.cached.Dashboard.Operations[0].PublicEvidence[0].Member = "public/../round-1-agent.log"
	if _, err := source.Evidence(t.Context(), id, digest, firstSHA); !errors.Is(err, errEvidenceMissing) {
		t.Fatalf("unbound path returned %v", err)
	}

	if reads := upstreamReads.Load(); reads != 3 {
		t.Errorf("unexpected upstream read count: %d", reads)
	}
}

func TestHistoricalEvidenceRejectsSignedLegacyCheckpoint(t *testing.T) {
	fixture, err := os.ReadFile("../../fixtures/snapshot/dashboard.json")
	if err != nil {
		t.Fatal(err)
	}

	legacy := bytes.Replace(fixture, []byte(databranch.DashboardSchemaVersion), []byte("snapforge-dashboard-v1"), 1)
	fake := &fakeGitHub{sha: firstSHA, trusted: true, fixture: legacy, failRef: true}

	server := httptest.NewServer(fake.handler(t))
	defer server.Close()

	source := NewSource(staticClient(t, server.URL), SourceOptions{Repository: "clwsgruk/snapforge"})
	source.cached = &databranch.Revision{SHA: secondSHA, Trusted: true}

	_, err = source.Evidence(t.Context(), "op-repair", operation.PayloadDigest([]byte("patch")), firstSHA)
	if err == nil || !strings.Contains(err.Error(), "schema_version") {
		t.Fatalf("legacy revision was allowed to supply evidence references: %v", err)
	}

	if refs, commits, raws := fake.counts(); refs != 0 || commits != 1 || raws != 1 {
		t.Fatalf("unexpected reads: refs=%d commits=%d contents=%d", refs, commits, raws)
	}
}
