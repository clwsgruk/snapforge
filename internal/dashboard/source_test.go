package dashboard

import (
	"context"
	"encoding/json"
	"errors"
	"net/http"
	"net/http/httptest"
	"net/url"
	"os"
	"slices"
	"strconv"
	"strings"
	"sync"
	"testing"
	"time"

	"github.com/clwsgruk/snapforge/internal/databranch"
	gh "github.com/clwsgruk/snapforge/internal/github"
	"github.com/clwsgruk/snapforge/internal/observation"
	"github.com/clwsgruk/snapforge/internal/operation"
	"hegel.dev/go/hegel"
)

const (
	firstSHA  = "ad613956c9ae1f8cb4fd92a286232fe5b4b1f93a"
	secondSHA = "bbbbbbbbbbbbbbbbbbbbbbbbbbbbbbbbbbbbbbbb"
)

type fakeGitHub struct {
	mu      sync.Mutex
	sha     string
	trusted bool
	failRef bool
	failRaw bool
	refs    int
	commits int
	raws    int
	fixture []byte
}

func (f *fakeGitHub) handler(t *testing.T) http.Handler {
	return http.HandlerFunc(func(writer http.ResponseWriter, request *http.Request) {
		f.mu.Lock()
		defer f.mu.Unlock()

		if request.Header.Get("Authorization") != "token test-installation-token" {
			t.Errorf("GitHub authorization = %q", request.Header.Get("Authorization"))
		}

		writer.Header().Set("Content-Type", "application/json")

		switch request.URL.Path {
		case "/repos/clwsgruk/snapforge/git/ref/heads/data":
			f.refs++
			if f.failRef {
				http.Error(writer, `{"message":"temporary ref failure"}`, http.StatusInternalServerError)

				return
			}

			writeJSON(t, writer, map[string]any{"object": map[string]string{"type": "commit", "sha": f.sha}})
		case "/repos/clwsgruk/snapforge/commits/" + firstSHA, "/repos/clwsgruk/snapforge/commits/" + secondSHA:
			f.commits++

			authorID := int64(363120791)
			if !f.trusted {
				authorID = 42
			}

			writeJSON(t, writer, map[string]any{
				"sha":       f.sha,
				"author":    map[string]any{"id": authorID, "login": "snapforge-publisher[bot]", "type": "Bot"},
				"committer": map[string]any{"id": 19864447, "login": "web-flow", "type": "User"},
				"commit": map[string]any{
					"author":       map[string]string{"email": "363120791+snapforge-publisher[bot]@users.noreply.github.com"},
					"committer":    map[string]string{"email": "noreply@github.com"},
					"verification": map[string]bool{"verified": f.trusted},
				},
			})
		case "/repos/clwsgruk/snapforge/contents/dashboard.json":
			f.raws++
			if request.URL.Query().Get("ref") != f.sha {
				t.Errorf("raw contents ref = %q, want %q", request.URL.Query().Get("ref"), f.sha)
			}

			if f.failRaw {
				http.Error(writer, `{"message":"temporary contents failure"}`, http.StatusInternalServerError)

				return
			}

			writer.Header().Set("Content-Type", "application/vnd.github.raw+json")

			if _, err := writer.Write(f.fixture); err != nil {
				t.Errorf("write dashboard fixture: %v", err)
			}
		default:
			http.NotFound(writer, request)
		}
	})
}

func (f *fakeGitHub) counts() (refs, commits, raws int) {
	f.mu.Lock()
	defer f.mu.Unlock()

	return f.refs, f.commits, f.raws
}

func TestSourcePinsSnapshotsAndDistinguishesStaleAndUntrusted(t *testing.T) {
	fixture, err := os.ReadFile("../../fixtures/snapshot/dashboard.json")
	if err != nil {
		t.Fatalf("read dashboard fixture: %v", err)
	}

	fake := &fakeGitHub{sha: firstSHA, trusted: true, fixture: fixture}

	server := httptest.NewServer(fake.handler(t))
	defer server.Close()

	now := time.Date(2026, time.November, 30, 15, 30, 0, 0, time.UTC)
	source := NewSource(staticClient(t, server.URL), SourceOptions{
		Repository: "clwsgruk/snapforge", StateRef: "refs/heads/data", SnapshotPath: "dashboard.json", Now: func() time.Time { return now },
	})

	view, err := source.Current(t.Context())
	if err != nil {
		t.Fatalf("initial Current: %v", err)
	}

	if !view.Trusted || view.Stale || !view.ScanOverdue || !view.MutationsEnabled {
		t.Errorf("initial health: trusted=%t stale=%t overdue=%t mutations=%t", view.Trusted, view.Stale, view.ScanOverdue, view.MutationsEnabled)
	}

	if len(view.AllowedControls) == 0 || !view.AllowedControls[0].Enabled || view.AllowedControls[0].Action != "scan-now" {
		t.Errorf("trusted API did not advertise Scan now: %+v", view.AllowedControls)
	}

	if view.CollectedAt != "2026-11-30T11:22:31Z" || !view.GeneratedAt.Equal(time.Date(2026, time.November, 30, 12, 5, 0, 0, time.UTC)) {
		t.Errorf("snapshot times: collected=%q generated=%s", view.CollectedAt, view.GeneratedAt)
	}

	if view.ControllerRepository != "clwsgruk/snapforge" {
		t.Errorf("controller repository = %q", view.ControllerRepository)
	}

	if _, err := source.Current(t.Context()); err != nil {
		t.Fatalf("unchanged Current: %v", err)
	}

	assertCounts(t, fake, 2, 1, 1)

	fake.mu.Lock()
	fake.failRef = true
	fake.mu.Unlock()

	view, err = source.Current(t.Context())
	if err != nil {
		t.Fatalf("stale Current: %v", err)
	}

	if !view.Stale || !view.Trusted || view.DataSHA != firstSHA || view.FetchError == "" || view.MutationsEnabled {
		t.Errorf("stale view: sha=%q stale=%t error=%q mutations=%t", view.DataSHA, view.Stale, view.FetchError, view.MutationsEnabled)
	}

	cached, err := source.Cached()
	if err != nil || !cached.Stale || cached.MutationsEnabled || cached.FetchError != view.FetchError {
		t.Errorf("Cached after failed poll: view=%+v err=%v", cached, err)
	}

	assertCounts(t, fake, 3, 1, 1)

	fake.mu.Lock()
	fake.failRef = false
	fake.mu.Unlock()

	view, err = source.Current(t.Context())
	if err != nil || view.Stale || !view.MutationsEnabled {
		t.Fatalf("recovered Current: stale=%t err=%v", view.Stale, err)
	}

	assertCounts(t, fake, 4, 1, 1)

	fake.mu.Lock()
	fake.sha = secondSHA
	fake.trusted = false
	fake.mu.Unlock()

	view, err = source.Current(t.Context())
	if err != nil {
		t.Fatalf("untrusted Current: %v", err)
	}

	if view.Trusted || !strings.Contains(view.TrustWarning, "Untrusted data commit") || view.MutationsEnabled {
		t.Errorf("untrusted view = %+v", view)
	}

	assertCounts(t, fake, 5, 2, 2)
}

func TestSourceReportsInitialFetchFailureWithoutInventingCache(t *testing.T) {
	fixture, err := os.ReadFile("../../fixtures/snapshot/dashboard.json")
	if err != nil {
		t.Fatalf("read dashboard fixture: %v", err)
	}

	fake := &fakeGitHub{sha: firstSHA, trusted: true, failRaw: true, fixture: fixture}

	server := httptest.NewServer(fake.handler(t))
	defer server.Close()

	source := NewSource(staticClient(t, server.URL), SourceOptions{
		Repository: "clwsgruk/snapforge", StateRef: "refs/heads/data", SnapshotPath: "dashboard.json",
	})

	view, err := source.Current(t.Context())
	if !errors.Is(err, ErrNoSnapshot) {
		t.Fatalf("initial fetch error = %v, want ErrNoSnapshot", err)
	}

	if view.Stale || view.DataSHA != "" || view.FetchError == "" || view.MutationsEnabled {
		t.Errorf("initial failure view = %+v", view)
	}
}

func TestViewJSONArrays(t *testing.T) {
	source := NewSource(nil, SourceOptions{})

	hegel.Test(t, func(ht *hegel.T) {
		ids := hegel.Draw(ht, hegel.Lists(hegel.Integers(1, 10000)).MaxSize(10))
		dashboard := databranch.Dashboard{LastScan: &databranch.Scan{}}
		want := []string{}

		for _, id := range ids {
			name := strconv.Itoa(id)
			want = append(want, name)
			dashboard.Operations = append(dashboard.Operations, databranch.Operation{ID: name, Attempts: []databranch.Attempt{{Iteration: 1}}})
			dashboard.Classifications = append(dashboard.Classifications, observation.Classification{FindingID: name})
		}

		data, err := json.Marshal(source.view(databranch.Revision{Dashboard: dashboard}))
		if err != nil {
			ht.Fatal(err)
		}

		var fields map[string]json.RawMessage
		if err := json.Unmarshal(data, &fields); err != nil {
			ht.Fatal(err)
		}

		for key := range strings.FieldsSeq("repositories failed_runs in_progress_runs disabled_workflows workflow_filename_drift pull_requests testing_issues config_errors coverage findings classification_history operations pending_actions allowed_controls audit requested_reruns") {
			if !strings.HasPrefix(string(fields[key]), "[") {
				ht.Fatalf("expected %s array, got %s", key, fields[key])
			}
		}

		var view View
		if err := json.Unmarshal(data, &view); err != nil {
			ht.Fatal(err)
		}

		if len(view.Operations) != len(want) || len(view.ClassificationHistory) != len(want) {
			ht.Fatal("projection lost entries")
		}

		for i, id := range want {
			op, c := view.Operations[i], view.ClassificationHistory[i]
			if op.ID != id || c.FindingID != id || op.Phases == nil || c.Evidence == nil {
				ht.Fatalf("unexpected entry for %s: %s", id, data)
			}
		}
	}, hegel.WithTestCases(1000))
}

func TestViewControls(t *testing.T) {
	source := NewSource(nil, SourceOptions{})

	hegel.Test(t, func(ht *hegel.T) {
		trusted := hegel.Draw(ht, hegel.Booleans())
		subject := hegel.Draw(ht, hegel.FromRegex(`action-[a-z0-9]{1,32}`, true))
		binding := operation.PayloadDigest(hegel.Draw(ht, hegel.Binary(0, 64)))
		expected := []databranch.Control{
			{Action: "approve", SubjectID: subject, BindingHash: binding, Enabled: hegel.Draw(ht, hegel.Booleans())},
			{Action: "reject", SubjectID: subject, BindingHash: binding, Enabled: hegel.Draw(ht, hegel.Booleans())},
			{Action: "scan-now", Enabled: true},
		}
		controls := []databranch.Control{{Action: "cancel", Enabled: true}}

		controls = append(controls, expected[:2]...)
		if hegel.Draw(ht, hegel.Booleans()) {
			expected[2].Enabled = hegel.Draw(ht, hegel.Booleans())
			controls = append(controls, expected[2])
		}

		original := slices.Clone(controls)

		view := source.view(databranch.Revision{Dashboard: databranch.Dashboard{AllowedControls: controls}, Trusted: trusted})
		if !slices.Equal(original, controls) || view.MutationsEnabled != trusted || len(view.AllowedControls) != len(expected) {
			ht.Fatalf("mutated snapshot or wrong controls: %+v", view.AllowedControls)
		}

		for _, want := range expected {
			if !slices.ContainsFunc(view.AllowedControls, func(c databranch.Control) bool {
				return c.Action == want.Action && c.SubjectID == want.SubjectID && c.BindingHash == want.BindingHash && c.Enabled == (trusted && want.Enabled)
			}) {
				ht.Fatalf("trusted=%t, missing control %+v in %+v", trusted, want, view.AllowedControls)
			}
		}
	}, hegel.WithTestCases(1000))
}

func staticClient(t *testing.T, serverURL string) ClientProvider {
	t.Helper()

	return func(_ context.Context) (ReadClient, error) {
		target, err := url.Parse(serverURL)
		if err != nil {
			return nil, err
		}

		return gh.NewWithToken(gh.Options{AuthToken: "test-installation-token", Transport: rewriteTransport{target: target}})
	}
}

type rewriteTransport struct{ target *url.URL }

func (tr rewriteTransport) RoundTrip(request *http.Request) (*http.Response, error) {
	redirected := request.Clone(request.Context())
	redirected.URL.Scheme = tr.target.Scheme
	redirected.URL.Host = tr.target.Host
	redirected.Host = tr.target.Host

	return http.DefaultTransport.RoundTrip(redirected)
}

func assertCounts(t *testing.T, fake *fakeGitHub, wantRefs, wantCommits, wantRaws int) {
	t.Helper()

	refs, commits, raws := fake.counts()
	if refs != wantRefs || commits != wantCommits || raws != wantRaws {
		t.Fatalf("GitHub reads: refs=%d/%d commits=%d/%d raw=%d/%d", refs, wantRefs, commits, wantCommits, raws, wantRaws)
	}
}

func writeJSON(t *testing.T, writer http.ResponseWriter, value any) {
	t.Helper()

	if err := json.NewEncoder(writer).Encode(value); err != nil {
		t.Errorf("encode fake GitHub response: %v", err)
	}
}

func TestViewCountsOnlyTraceablePendingWork(t *testing.T) {
	source := NewSource(nil, SourceOptions{})
	revision := databranch.Revision{Dashboard: databranch.Dashboard{Operations: []databranch.Operation{
		{ID: "historical", Status: operation.StatusPending},
		{ID: "owned", Status: operation.StatusPending, Owner: &operation.ClaimOwner{
			Run: operation.Run{Repository: "clwsgruk/snapforge", Workflow: operation.MonitorWorkflow, ID: 42, Attempt: 1},
			Ref: "refs/heads/main",
		}},
		{ID: "queued", Status: operation.StatusPending, Phases: []databranch.Phase{{Status: databranch.PhaseQueued}}},
		{ID: "completed-phase", Status: operation.StatusPending, Phases: []databranch.Phase{{Status: databranch.PhaseSuccess}}},
	}}}

	view := source.view(revision)
	if view.Summary.InProgressCount != 2 || len(view.Operations) != 4 {
		t.Fatalf("in-progress count = %d and history size = %d, want 2 and 4", view.Summary.InProgressCount, len(view.Operations))
	}
}

func TestViewOmitsCancellationSuggestionsInOlderSnapshots(t *testing.T) {
	source := NewSource(nil, SourceOptions{})
	revision := databranch.Revision{Trusted: true, Dashboard: databranch.Dashboard{
		PendingActions: []databranch.PendingAction{
			{ID: "running", Kind: string(operation.ActionCancel), State: databranch.ActionPending},
			{ID: "notice", Kind: string(operation.ActionNotify), State: databranch.ActionPending},
		},
		AllowedControls: []databranch.Control{
			{SubjectID: "running", Action: string(operation.ActionCancel), Enabled: true},
			{SubjectID: "notice", Action: string(operation.ActionNotify), Enabled: true},
		},
	}}

	view := source.view(revision)
	if len(view.PendingActions) != 1 || view.PendingActions[0].ID != "notice" || view.Summary.NeedsReviewCount != 1 {
		t.Fatalf("unexpected pending actions or count: %+v, %d", view.PendingActions, view.Summary.NeedsReviewCount)
	}

	for _, control := range view.AllowedControls {
		if control.Action == string(operation.ActionCancel) {
			t.Fatal("old snapshot still authorizes a new cancellation")
		}
	}
}

func TestHistoricalDashboardDoesNotAuthorizeActionsOrReplaceHead(t *testing.T) {
	fixture, err := os.ReadFile("../../fixtures/snapshot/dashboard.json")
	if err != nil {
		t.Fatal(err)
	}

	fake := &fakeGitHub{sha: secondSHA, trusted: true, fixture: fixture}

	server := httptest.NewServer(fake.handler(t))
	defer server.Close()

	source := NewSource(staticClient(t, server.URL), SourceOptions{Repository: "clwsgruk/snapforge"})
	if _, err := source.Current(t.Context()); err != nil {
		t.Fatal(err)
	}
	// Only the historical commit and its pinned contents should be requested now.
	fake.mu.Lock()
	fake.sha, fake.failRef = firstSHA, true
	fake.mu.Unlock()

	handler := MustNewBranchHandler(BranchHandlerOptions{Reader: source, AllowedHosts: []string{"example.com"}})
	url := "/api/v1/dashboard?revision=" + firstSHA
	w := httptest.NewRecorder()
	handler.ServeHTTP(w, httptest.NewRequest(http.MethodGet, url, nil))

	var view struct {
		View
		CSRFToken string `json:"csrf_token"`
	}
	if err := json.Unmarshal(w.Body.Bytes(), &view); err != nil {
		t.Fatal(err)
	}

	if w.Code != http.StatusOK || view.DataSHA != firstSHA || !view.Trusted || view.MutationsEnabled || view.CSRFToken != "" {
		t.Fatalf("historical projection: %+v (status %d)", view, w.Code)
	}

	for _, ctrl := range view.AllowedControls {
		if ctrl.Enabled {
			t.Fatalf("historical control enabled: %+v", ctrl)
		}
	}

	cached, err := source.Cached()
	if err != nil || cached.DataSHA != secondSHA {
		t.Fatalf("current cache changed: %s %v", cached.DataSHA, err)
	}

	if refs, _, _ := fake.counts(); refs != 1 {
		t.Fatalf("historical request resolved current ref: %d", refs)
	}

	post := httptest.NewRecorder()
	handler.ServeHTTP(post, httptest.NewRequest(http.MethodPost, "/api/v1/actions?revision="+firstSHA, nil))

	if post.Code != http.StatusForbidden {
		t.Errorf("historical action response = %d", post.Code)
	}

	fake.mu.Lock()
	fake.trusted = false
	fake.mu.Unlock()

	if _, err := source.Historical(t.Context(), firstSHA); err == nil {
		t.Fatal("untrusted historical revision served")
	}

	if _, err := source.Historical(t.Context(), "refs/heads/data"); err == nil {
		t.Fatal("mutable revision served")
	}
}

func TestHealthDoesNotWaitForPoll(t *testing.T) {
	started, release := make(chan struct{}), make(chan struct{})
	source := NewSource(func(context.Context) (ReadClient, error) {
		close(started)
		<-release

		return nil, context.Canceled
	}, SourceOptions{})
	source.cached = &databranch.Revision{SHA: firstSHA, Trusted: true}

	done := make(chan struct{})
	go func() { defer close(done); _, _ = source.Current(t.Context()) }()

	<-started

	defer func() { close(release); <-done }()

	health := make(chan View, 1)

	go func() { v, _ := source.Cached(); health <- v }()

	select {
	case v := <-health:
		if v.DataSHA != firstSHA || v.MutationsEnabled {
			t.Fatalf("cached snapshot = %+v", v)
		}
	case <-time.After(time.Second):
		t.Fatal("health blocked behind GitHub")
	}
}
