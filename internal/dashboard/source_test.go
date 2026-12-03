package dashboard

import (
	"context"
	"encoding/json"
	"errors"
	"net/http"
	"net/http/httptest"
	"net/url"
	"os"
	"reflect"
	"strings"
	"sync"
	"testing"
	"time"

	"github.com/clwsgruk/snapforge/internal/databranch"
	gh "github.com/clwsgruk/snapforge/internal/github"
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

	now := time.Date(2026, time.November, 30, 14, 30, 0, 0, time.UTC)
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

func TestViewNormalisesEverySliceAndGatesControlsOnTrust(t *testing.T) {
	fixture, err := os.ReadFile("../../fixtures/snapshot/dashboard.json")
	if err != nil {
		t.Fatalf("read dashboard fixture: %v", err)
	}

	base, err := databranch.DecodeDashboard(fixture)
	if err != nil {
		t.Fatalf("decode dashboard fixture: %v", err)
	}

	hegel.Test(t, func(ht *hegel.T) {
		dashboard := base
		dashboard.Observations.FailedRuns = list(base.Observations.FailedRuns)
		dashboard.Observations.InProgressRuns = list(base.Observations.InProgressRuns)
		dashboard.Operations = list(base.Operations)
		dashboard.Classifications = list(base.Classifications)

		if hegel.Draw(ht, hegel.Booleans()) {
			dashboard.Findings = nil
		}

		if hegel.Draw(ht, hegel.Booleans()) {
			dashboard.PendingActions = nil
		}

		if hegel.Draw(ht, hegel.Booleans()) {
			dashboard.Coverage = nil
		}

		if hegel.Draw(ht, hegel.Booleans()) {
			dashboard.Classifications = nil
		}

		if hegel.Draw(ht, hegel.Booleans()) {
			dashboard.AllowedControls = nil
		}

		if hegel.Draw(ht, hegel.Booleans()) {
			dashboard.Audit = nil
		}

		if hegel.Draw(ht, hegel.Booleans()) {
			dashboard.Settings = nil
		}

		if hegel.Draw(ht, hegel.Booleans()) {
			dashboard.Observations.Repositories = nil
			dashboard.Observations.FailedRuns = nil
			dashboard.Observations.InProgressRuns = nil
			dashboard.Observations.DisabledWorkflows = nil
			dashboard.Observations.WorkflowFilenameDrift = nil
			dashboard.Observations.PullRequests = nil
			dashboard.Observations.TestingIssues = nil
			dashboard.Observations.ConfigErrors = nil
		}

		for index := range dashboard.Operations {
			if hegel.Draw(ht, hegel.Booleans()) {
				dashboard.Operations[index].Phases = nil
				dashboard.Operations[index].Attempts = nil
				dashboard.Operations[index].Receipts = nil
				dashboard.Operations[index].Evidence = nil
			}
		}

		encoded, err := dashboard.Encode()
		if err != nil {
			ht.Fatalf("encode generated dashboard: %v", err)
		}

		decoded, err := databranch.DecodeDashboard(encoded)
		if err != nil {
			ht.Fatalf("decode generated dashboard: %v", err)
		}

		source := NewSource(nil, SourceOptions{Now: func() time.Time { return base.GeneratedAt }})
		trusted := hegel.Draw(ht, hegel.Booleans())
		view := source.view(databranch.Revision{Dashboard: decoded, Trusted: trusted})
		assertNonNilSlices(ht, reflect.ValueOf(view), "view")

		if view.MutationsEnabled != trusted {
			ht.Fatalf("mutations enabled = %t, trusted = %t", view.MutationsEnabled, trusted)
		}

		for index, control := range view.AllowedControls {
			enabled := trusted
			if index < len(decoded.AllowedControls) {
				enabled = trusted && decoded.AllowedControls[index].Enabled
			}

			if control.Enabled != enabled {
				ht.Fatalf("control %+v enabled = %t, want %t", control, control.Enabled, enabled)
			}
		}
	})
}

func assertNonNilSlices(ht *hegel.T, value reflect.Value, path string) {
	if value.Kind() == reflect.Pointer {
		if value.IsNil() {
			return
		}

		value = value.Elem()
	}

	switch value.Kind() {
	case reflect.Slice:
		if value.IsNil() {
			ht.Fatalf("%s is a nil slice", path)
		}

		for index := range value.Len() {
			assertNonNilSlices(ht, value.Index(index), path+"[]")
		}
	case reflect.Struct:
		for index := range value.NumField() {
			if value.Type().Field(index).PkgPath != "" {
				continue
			}

			assertNonNilSlices(ht, value.Field(index), path+"."+value.Type().Field(index).Name)
		}
	}
}

func staticClient(t *testing.T, serverURL string) ClientProvider {
	t.Helper()

	return ClientProviderFunc(func(_ context.Context) (databranch.Client, error) {
		target, err := url.Parse(serverURL)
		if err != nil {
			return nil, err
		}

		return gh.NewWithToken(gh.Options{AuthToken: "test-installation-token", Transport: rewriteTransport{target: target}})
	})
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
			Ref: "refs/heads/gha",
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
