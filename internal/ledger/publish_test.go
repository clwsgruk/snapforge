package ledger

import (
	"bytes"
	"encoding/base64"
	"encoding/json"
	"errors"
	"fmt"
	"maps"
	"net/http"
	"net/http/httptest"
	"strings"
	"sync"
	"testing"
	"time"

	"github.com/clwsgruk/snapforge/internal/databranch"
	"github.com/clwsgruk/snapforge/internal/operation"
)

type fakeCommit struct {
	sha     string
	tree    string
	parents []string
}

type fakeGit struct {
	mu            sync.Mutex
	next          int
	refs          map[string]string
	commits       map[string]fakeCommit
	trees         map[string]map[string]string
	blobs         map[string][]byte
	beforePatch   func()
	ambiguousOnce bool
	patchSuccess  int
}

func newFakeGit() *fakeGit {
	return &fakeGit{
		refs: make(map[string]string), commits: make(map[string]fakeCommit),
		trees: make(map[string]map[string]string), blobs: make(map[string][]byte),
	}
}

func (f *fakeGit) id() string {
	f.next++

	return fmt.Sprintf("%040d", f.next)
}

func (f *fakeGit) ServeHTTP(w http.ResponseWriter, r *http.Request) {
	if r.URL.Path == "/repos/clwsgruk/snapforge/git/ref/heads/data" && r.Method == http.MethodGet {
		f.mu.Lock()
		defer f.mu.Unlock()

		sha := f.refs["refs/heads/data"]
		if sha == "" {
			w.WriteHeader(http.StatusNotFound)

			return
		}

		writeFakeJSON(w, map[string]any{"object": map[string]any{"sha": sha}})

		return
	}

	if strings.HasPrefix(r.URL.Path, "/repos/clwsgruk/snapforge/contents/") && r.Method == http.MethodGet {
		path := strings.TrimPrefix(r.URL.Path, "/repos/clwsgruk/snapforge/contents/")
		sha := r.URL.Query().Get("ref")

		f.mu.Lock()
		defer f.mu.Unlock()

		commit := f.commits[sha]
		blob := f.trees[commit.tree][path]

		content, ok := f.blobs[blob]
		if !ok {
			w.WriteHeader(http.StatusNotFound)

			return
		}

		_, _ = w.Write(content)

		return
	}

	if r.URL.Path == "/repos/clwsgruk/snapforge/git/refs/heads/data" && r.Method == http.MethodPatch {
		f.updateRef(w, r)

		return
	}

	if r.URL.Path == "/repos/clwsgruk/snapforge/git/refs" && r.Method == http.MethodPost {
		f.createRef(w, r)

		return
	}

	if r.URL.Path == "/repos/clwsgruk/snapforge/git/blobs" && r.Method == http.MethodPost {
		f.createBlob(w, r)

		return
	}

	if r.URL.Path == "/repos/clwsgruk/snapforge/git/trees" && r.Method == http.MethodPost {
		f.createTree(w, r)

		return
	}

	if r.URL.Path == "/repos/clwsgruk/snapforge/git/commits" && r.Method == http.MethodPost {
		f.createCommit(w, r)

		return
	}

	f.mu.Lock()
	defer f.mu.Unlock()

	switch {
	case strings.HasPrefix(r.URL.Path, "/repos/clwsgruk/snapforge/git/commits/"):
		commit := f.commits[strings.TrimPrefix(r.URL.Path, "/repos/clwsgruk/snapforge/git/commits/")]
		if commit.sha == "" {
			w.WriteHeader(http.StatusNotFound)

			return
		}

		parents := make([]map[string]string, 0, len(commit.parents))
		for _, parent := range commit.parents {
			parents = append(parents, map[string]string{"sha": parent})
		}

		writeFakeJSON(w, map[string]any{"sha": commit.sha, "tree": map[string]any{"sha": commit.tree}, "parents": parents})
	case strings.HasPrefix(r.URL.Path, "/repos/clwsgruk/snapforge/git/trees/"):
		sha := strings.TrimPrefix(r.URL.Path, "/repos/clwsgruk/snapforge/git/trees/")

		entries, ok := f.trees[sha]
		if !ok {
			w.WriteHeader(http.StatusNotFound)

			return
		}

		tree := make([]map[string]string, 0, len(entries))
		for path, blob := range entries {
			tree = append(tree, map[string]string{"path": path, "mode": "100644", "type": "blob", "sha": blob})
		}

		writeFakeJSON(w, map[string]any{"sha": sha, "tree": tree, "truncated": false})
	case strings.HasPrefix(r.URL.Path, "/repos/clwsgruk/snapforge/git/blobs/"):
		content, ok := f.blobs[strings.TrimPrefix(r.URL.Path, "/repos/clwsgruk/snapforge/git/blobs/")]
		if !ok {
			w.WriteHeader(http.StatusNotFound)

			return
		}

		writeFakeJSON(w, map[string]any{"content": base64.StdEncoding.EncodeToString(content), "encoding": "base64"})
	default:
		w.WriteHeader(http.StatusNotFound)
	}
}

func (f *fakeGit) createBlob(w http.ResponseWriter, r *http.Request) {
	var body struct {
		Content  string `json:"content"`
		Encoding string `json:"encoding"`
	}
	if err := json.NewDecoder(r.Body).Decode(&body); err != nil {
		w.WriteHeader(http.StatusBadRequest)

		return
	}

	content := []byte(body.Content)
	switch body.Encoding {
	case "base64":
		decoded, err := base64.StdEncoding.DecodeString(body.Content)
		if err != nil {
			w.WriteHeader(http.StatusBadRequest)

			return
		}

		content = decoded
	case "utf-8":
	default:
		w.WriteHeader(http.StatusBadRequest)

		return
	}

	f.mu.Lock()
	defer f.mu.Unlock()

	sha := f.id()
	f.blobs[sha] = content
	writeFakeJSON(w, map[string]any{"sha": sha})
}

func (f *fakeGit) createTree(w http.ResponseWriter, r *http.Request) {
	var body struct {
		BaseTree string `json:"base_tree"`
		Tree     []struct {
			Path string `json:"path"`
			SHA  string `json:"sha"`
			Type string `json:"type"`
		} `json:"tree"`
	}
	if err := json.NewDecoder(r.Body).Decode(&body); err != nil {
		w.WriteHeader(http.StatusBadRequest)

		return
	}

	f.mu.Lock()
	defer f.mu.Unlock()

	entries := make(map[string]string)
	maps.Copy(entries, f.trees[body.BaseTree])

	for _, entry := range body.Tree {
		entries[entry.Path] = entry.SHA
	}

	sha := f.id()
	f.trees[sha] = entries
	writeFakeJSON(w, map[string]any{"sha": sha})
}

func (f *fakeGit) createCommit(w http.ResponseWriter, r *http.Request) {
	var fields map[string]json.RawMessage
	if err := json.NewDecoder(r.Body).Decode(&fields); err != nil {
		w.WriteHeader(http.StatusBadRequest)

		return
	}

	if _, ok := fields["author"]; ok {
		http.Error(w, "author override forbidden", http.StatusBadRequest)

		return
	}

	if _, ok := fields["committer"]; ok {
		http.Error(w, "committer override forbidden", http.StatusBadRequest)

		return
	}

	var body struct {
		Message string   `json:"message"`
		Tree    string   `json:"tree"`
		Parents []string `json:"parents"`
	}
	if err := json.Unmarshal(mustFakeJSON(fields), &body); err != nil || body.Tree == "" || body.Parents == nil {
		w.WriteHeader(http.StatusBadRequest)

		return
	}

	f.mu.Lock()
	defer f.mu.Unlock()

	sha := f.id()
	f.commits[sha] = fakeCommit{sha: sha, tree: body.Tree, parents: body.Parents}
	writeFakeJSON(w, map[string]any{"sha": sha})
}

func mustFakeJSON(fields map[string]json.RawMessage) []byte {
	encoded, _ := json.Marshal(fields)

	return encoded
}

func (f *fakeGit) createRef(w http.ResponseWriter, r *http.Request) {
	var body struct {
		Ref string `json:"ref"`
		SHA string `json:"sha"`
	}
	if err := json.NewDecoder(r.Body).Decode(&body); err != nil {
		w.WriteHeader(http.StatusBadRequest)

		return
	}

	f.mu.Lock()
	defer f.mu.Unlock()

	if body.Ref != "refs/heads/data" || f.refs[body.Ref] != "" || f.commits[body.SHA].sha == "" {
		w.WriteHeader(http.StatusUnprocessableEntity)

		return
	}

	f.refs[body.Ref] = body.SHA

	w.WriteHeader(http.StatusCreated)
}

func (f *fakeGit) updateRef(w http.ResponseWriter, r *http.Request) {
	var body struct {
		SHA   string `json:"sha"`
		Force bool   `json:"force"`
	}
	if err := json.NewDecoder(r.Body).Decode(&body); err != nil || body.Force {
		w.WriteHeader(http.StatusBadRequest)

		return
	}

	if f.beforePatch != nil {
		f.beforePatch()
	}

	f.mu.Lock()
	defer f.mu.Unlock()

	head := f.refs["refs/heads/data"]

	commit := f.commits[body.SHA]
	if commit.sha == "" || len(commit.parents) != 1 || commit.parents[0] != head {
		w.WriteHeader(http.StatusUnprocessableEntity)

		return
	}

	f.refs["refs/heads/data"] = body.SHA

	f.patchSuccess++
	if f.ambiguousOnce {
		f.ambiguousOnce = false

		w.WriteHeader(http.StatusInternalServerError)

		return
	}

	w.WriteHeader(http.StatusOK)
}

func writeFakeJSON(w http.ResponseWriter, value any) {
	w.Header().Set("Content-Type", "application/json")
	_ = json.NewEncoder(w).Encode(value)
}

func newFakeAPI(t *testing.T) (*GitAPI, *fakeGit, *httptest.Server) {
	t.Helper()

	fake := newFakeGit()
	server := httptest.NewServer(fake)
	t.Cleanup(server.Close)

	api, err := NewGitAPI(GitAPIOptions{Repository: "clwsgruk/snapforge", Token: "app-installation-token", BaseURL: server.URL, HTTPClient: server.Client()})
	if err != nil {
		t.Fatalf("NewGitAPI(): %v", err)
	}

	return api, fake, server
}

func TestPublisherContentionReloadsAndKeepsBothEvents(t *testing.T) {
	api, fake, _ := newFakeAPI(t)

	publisher := Publisher{API: api, Options: testOptions(), RetryDelay: time.Nanosecond}
	if _, err := publisher.Bootstrap(t.Context()); err != nil {
		t.Fatalf("Bootstrap(): %v", err)
	}

	firstBatch, firstCoverage := testScanEvents(41, "snapcrafters/first", time.Unix(1_700_000_000, 0).UTC(), nil)
	secondBatch, secondCoverage := testScanEvents(42, "snapcrafters/second", time.Unix(1_700_000_100, 0).UTC(), nil)
	arrived := make(chan struct{}, 4)
	release := make(chan struct{})
	fake.beforePatch = func() {
		arrived <- struct{}{}

		<-release
	}

	type result struct {
		publication Publication
		err         error
	}

	results := make(chan result, 2)

	go func() {
		publication, err := publisher.Publish(t.Context(), []operation.Envelope{firstBatch, firstCoverage})
		results <- result{publication: publication, err: err}
	}()
	go func() {
		other := Publisher{API: api, Options: testOptions(), RetryDelay: time.Nanosecond}

		publication, err := other.Publish(t.Context(), []operation.Envelope{secondBatch, secondCoverage})
		results <- result{publication: publication, err: err}
	}()

	<-arrived
	<-arrived
	close(release)

	for range 2 {
		result := <-results
		if result.err != nil {
			t.Fatalf("Publish() under contention: %v", result.err)
		}

		if result.publication.Attempts < 1 {
			t.Fatal("publication did not report its attempts")
		}
	}

	head, err := api.currentHead(t.Context())
	if err != nil {
		t.Fatalf("currentHead(): %v", err)
	}

	events := []operation.Envelope{firstBatch, firstCoverage, secondBatch, secondCoverage}

	state, err := api.Load(t.Context(), head, events)
	if err != nil {
		t.Fatalf("Load(): %v", err)
	}

	for _, event := range events {
		if _, ok := state.Events[event.EventID]; !ok {
			t.Errorf("event %s was lost during contention", event.EventID)
		}
	}

	if fake.patchSuccess != 2 {
		t.Fatalf("successful competing commits = %d, want 2", fake.patchSuccess)
	}
}

func TestPublisherReplayAmbiguousResponseAndBootstrap(t *testing.T) {
	api, fake, _ := newFakeAPI(t)
	publisher := Publisher{API: api, Options: testOptions(), RetryDelay: time.Nanosecond}

	bootstrap, err := publisher.Bootstrap(t.Context())
	if err != nil {
		t.Fatalf("Bootstrap(): %v", err)
	}

	root := fake.commits[bootstrap.CommitSHA]
	if len(root.parents) != 0 || len(fake.trees[root.tree]) != 1 {
		t.Fatalf("bootstrap is not a data-only root: %+v", root)
	}

	if _, err := publisher.Bootstrap(t.Context()); !errors.Is(err, ErrBranchExists) {
		t.Fatalf("second Bootstrap() error = %v, want ErrBranchExists", err)
	}

	batch, coverage := testScanEvents(42, "snapcrafters/repository", time.Unix(1_700_000_000, 0).UTC(), nil)
	events := []operation.Envelope{batch, coverage}

	first, err := publisher.Publish(t.Context(), events)
	if err != nil {
		t.Fatalf("Publish(): %v", err)
	}

	created := len(fake.commits)

	replay, err := publisher.Publish(t.Context(), events)
	if err != nil {
		t.Fatalf("replay Publish(): %v", err)
	}

	if replay.CommitSHA != "" || len(fake.commits) != created {
		t.Fatalf("replay created a commit: %+v", replay)
	}

	if replay.Base.CommitSHA != first.CommitSHA {
		t.Fatalf("replay base = %s, want %s", replay.Base.CommitSHA, first.CommitSHA)
	}

	otherBatch, otherCoverage := testScanEvents(43, "snapcrafters/other", time.Unix(1_700_000_100, 0).UTC(), nil)
	fake.ambiguousOnce = true

	ambiguous, err := publisher.Publish(t.Context(), []operation.Envelope{otherBatch, otherCoverage})
	if err != nil {
		t.Fatalf("ambiguous Publish(): %v", err)
	}

	if ambiguous.CommitSHA == "" || fake.patchSuccess != 2 {
		t.Fatalf("ambiguous publication was not confirmed exactly once: %+v", ambiguous)
	}

	head, err := api.currentHead(t.Context())
	if err != nil {
		t.Fatalf("currentHead(): %v", err)
	}

	if head.CommitSHA != ambiguous.CommitSHA {
		t.Fatalf("confirmed head = %s, publication = %s", head.CommitSHA, ambiguous.CommitSHA)
	}
}

func TestPublishedDashboardMatchesAuditAtHead(t *testing.T) {
	api, fake, _ := newFakeAPI(t)

	publisher := Publisher{API: api, Options: testOptions(), RetryDelay: time.Nanosecond}
	if _, err := publisher.Bootstrap(t.Context()); err != nil {
		t.Fatalf("Bootstrap(): %v", err)
	}

	batch, coverage := testScanEvents(42, "snapcrafters/repository", time.Unix(1_700_000_000, 0).UTC(), nil)

	events := []operation.Envelope{batch, coverage}
	if _, err := publisher.Publish(t.Context(), events); err != nil {
		t.Fatalf("Publish(): %v", err)
	}

	head, err := api.currentHead(t.Context())
	if err != nil {
		t.Fatalf("currentHead(): %v", err)
	}

	entries := fake.trees[head.TreeSHA]

	dashboard, err := databranch.DecodeDashboard(fake.blobs[entries[databranch.DashboardPath]])
	if err != nil {
		t.Fatalf("decode committed dashboard: %v", err)
	}

	state, err := api.Load(t.Context(), head, events)
	if err != nil {
		t.Fatalf("Load(): %v", err)
	}

	for _, entry := range dashboard.Audit {
		receipt, ok := state.Events[entry.EventID]
		if !ok {
			t.Errorf("visible audit %s has no receipt at %s", entry.EventID, head.CommitSHA)

			continue
		}

		want, _ := json.Marshal(receipt.Entry)

		got, _ := json.Marshal(entry)
		if !bytes.Equal(got, want) {
			t.Errorf("audit %s projection differs from its receipt", entry.EventID)
		}

		if entries[auditIndexPath(entry.EventID)] == "" {
			t.Errorf("audit %s has no path-based dedupe index", entry.EventID)
		}
	}
}

func TestPublisherRequiresBootstrap(t *testing.T) {
	api, _, _ := newFakeAPI(t)

	publisher := Publisher{API: api, Options: testOptions()}
	if _, err := publisher.Publish(t.Context(), nil); !errors.Is(err, ErrNoDataBranch) {
		t.Fatalf("Publish() error = %v, want ErrNoDataBranch", err)
	}
}
