package ledger

import (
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

func TestBootstrapOnlyCreatesAbsentDataRef(t *testing.T) {
	api, fake, server := newFakeAPI(t)
	defer server.Close()

	publisher := Publisher{API: api, Options: testOptions()}

	genesis, err := publisher.Bootstrap(t.Context())
	if err != nil {
		t.Fatal(err)
	}

	if fake.refs["refs/heads/data"] != genesis.CommitSHA {
		t.Fatalf("data head = %s, want %s", fake.refs["refs/heads/data"], genesis.CommitSHA)
	}

	if _, err := publisher.Bootstrap(t.Context()); !errors.Is(err, ErrBranchExists) {
		t.Fatalf("bootstrap over existing head: %v", err)
	}

	if fake.refs["refs/heads/data"] != genesis.CommitSHA {
		t.Fatal("bootstrap replaced the existing ref")
	}
}
