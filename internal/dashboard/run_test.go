package dashboard

import (
	"context"
	"crypto/rand"
	"crypto/rsa"
	"crypto/x509"
	"encoding/json"
	"encoding/pem"
	"io"
	"log/slog"
	"net"
	"net/http"
	"net/http/httptest"
	"net/url"
	"os"
	"strings"
	"sync"
	"testing"
	"time"

	gh "github.com/clwsgruk/snapforge/internal/github"
)

type dashboardGitHub struct {
	mu      sync.Mutex
	sha     string
	trusted bool
	failRef bool
	failRaw bool
	raws    int
	fixture []byte
}

func (f *dashboardGitHub) ServeHTTP(writer http.ResponseWriter, request *http.Request) {
	f.mu.Lock()
	defer f.mu.Unlock()

	writer.Header().Set("Content-Type", "application/json")

	switch request.URL.Path {
	case "/app":
		writeDashboardJSON(writer, map[string]any{"id": int64(defaultAppID), "slug": "snapforge-operator"})
	case "/app/installations/187507950":
		writeDashboardJSON(writer, map[string]any{"id": int64(defaultInstallID), "app_id": int64(defaultAppID)})
	case "/app/installations/187507950/access_tokens":
		writeDashboardJSON(writer, map[string]any{
			"token": "test-installation-token", "expires_at": time.Now().Add(time.Hour).Format(time.RFC3339),
		})
	case "/repos/clwsgruk/snapforge":
		writeDashboardJSON(writer, map[string]string{"full_name": "clwsgruk/snapforge"})
	case "/repos/clwsgruk/snapforge/git/ref/heads/data":
		if f.failRef {
			http.Error(writer, `{"message":"temporary ref failure"}`, http.StatusInternalServerError)

			return
		}

		writeDashboardJSON(writer, map[string]any{"object": map[string]string{"type": "commit", "sha": f.sha}})
	case "/repos/clwsgruk/snapforge/commits/" + f.sha:
		authorID := int64(363120791)
		if !f.trusted {
			authorID = 42
		}

		writeDashboardJSON(writer, map[string]any{
			"sha": f.sha, "node_id": "C_test", "html_url": "https://github.com/clwsgruk/snapforge/commit/" + f.sha,
			"commit": map[string]any{
				"message": "chore(data): initialize the data branch",
				"author": map[string]any{
					"name": "snapforge-publisher[bot]", "email": "363120791+snapforge-publisher[bot]@users.noreply.github.com",
					"date": "2026-11-30T19:13:38Z",
				},
				"committer": map[string]any{
					"name": "GitHub", "email": "noreply@github.com", "date": "2026-11-30T19:13:38Z",
				},
				"tree": map[string]string{"sha": "9604d11cfd700d8746e276ea8aed5898cf0ac172"},
				"verification": map[string]any{
					"verified": f.trusted, "reason": "valid", "signature": "test-signature",
					"payload":     "author snapforge-publisher[bot] <363120791+snapforge-publisher[bot]@users.noreply.github.com>\ncommitter GitHub <noreply@github.com>",
					"verified_at": "2026-11-30T19:13:38Z",
				},
			},
			"author": map[string]any{
				"id": authorID, "login": "snapforge-publisher[bot]", "type": "Bot",
				"node_id": "BOT_kgDOFaTIlw", "site_admin": false,
			},
			"committer": map[string]any{
				"id": int64(19864447), "login": "web-flow", "type": "User",
				"node_id": "MDQ6VXNlcjE5ODY0NDQ3", "site_admin": false,
			},
			"parents": []any{},
		})
	case "/repos/clwsgruk/snapforge/contents/dashboard.json":
		f.raws++
		if f.failRaw {
			http.Error(writer, `{"message":"temporary raw failure"}`, http.StatusInternalServerError)

			return
		}

		writer.Header().Set("Content-Type", "application/vnd.github.raw+json")
		_, _ = writer.Write(f.fixture) // The test server cannot recover a client disconnect.
	default:
		http.NotFound(writer, request)
	}
}

func TestDashboardServesFixtureAndRecoversFromInitialFetchFailure(t *testing.T) {
	fixture, err := os.ReadFile("../../fixtures/snapshot/dashboard.json")
	if err != nil {
		t.Fatalf("read dashboard fixture: %v", err)
	}

	privateKey, err := rsa.GenerateKey(rand.Reader, 2048)
	if err != nil {
		t.Fatalf("generate operator key: %v", err)
	}

	keyPEM := pem.EncodeToMemory(&pem.Block{Type: "RSA PRIVATE KEY", Bytes: x509.MarshalPKCS1PrivateKey(privateKey)})
	fake := &dashboardGitHub{sha: "ad613956c9ae1f8cb4fd92a286232fe5b4b1f93a", trusted: true, failRaw: true, fixture: fixture}

	gitHubServer := httptest.NewServer(fake)
	defer gitHubServer.Close()

	target, err := url.Parse(gitHubServer.URL)
	if err != nil {
		t.Fatalf("parse fake GitHub URL: %v", err)
	}

	auth, err := gh.NewAppAuth(gh.AppOptions{
		AppID: defaultAppID, InstallationID: defaultInstallID, Repository: defaultRepository, PrivateKey: keyPEM,
		APIURL: gitHubServer.URL, Transport: dashboardTransport{target: target},
	})
	if err != nil {
		t.Fatalf("NewAppAuth: %v", err)
	}

	listener, err := net.Listen("tcp", "127.0.0.1:0")
	if err != nil {
		t.Fatalf("reserve dashboard listener: %v", err)
	}

	cfg := defaultConfig()
	cfg.Listen = listener.Addr().String()
	cfg.AllowedHosts = []string{listener.Addr().String()}

	ctx, cancel := context.WithCancel(t.Context())
	defer cancel()

	ready := make(chan struct{})
	result := make(chan error, 1)

	go func() {
		result <- runWithAuth(ctx, cfg, auth, runtimeOptions{
			listen: func(_, _ string) (net.Listener, error) { return listener, nil },
			logger: slog.New(slog.DiscardHandler), ready: ready,
		})
	}()

	select {
	case <-ready:
	case err := <-result:
		t.Fatalf("dashboard exited before serving: %v", err)
	case <-time.After(5 * time.Second):
		t.Fatal("dashboard did not become ready")
	}

	client := &http.Client{Timeout: 5 * time.Second}
	endpoint := "http://" + listener.Addr().String() + "/api/v1/dashboard"
	response, body := getDashboardResponse(t, client, endpoint)

	_ = response.Body.Close()
	if response.StatusCode != http.StatusServiceUnavailable || !strings.Contains(string(body), "initial-fetch-failed") {
		t.Fatalf("initial fetch response = %d %s", response.StatusCode, body)
	}

	fake.mu.Lock()
	fake.failRaw = false
	fake.mu.Unlock()

	view := readDashboardView(t, client, endpoint)
	if view.CollectedAt != "2026-11-30T11:22:31Z" || view.GeneratedAt.IsZero() || !view.ScanOverdue || !view.Trusted || view.Stale {
		t.Errorf("recovered dashboard view = %+v", view)
	}

	failedRepair := ""

	for _, operation := range view.Operations {
		if operation.ID == "op-repair-audacity-2" {
			failedRepair = operation.Label
		}
	}

	if failedRepair != "Validation failed · 3 of 3 attempts" {
		t.Errorf("failed repair label = %q", failedRepair)
	}

	fake.mu.Lock()
	rawAfterSuccess := fake.raws
	fake.mu.Unlock()

	_ = readDashboardView(t, client, endpoint)

	fake.mu.Lock()
	rawAfterUnchangedPoll := fake.raws
	fake.sha = strings.Repeat("b", 40)
	fake.trusted = false
	fake.mu.Unlock()

	if rawAfterUnchangedPoll != rawAfterSuccess {
		t.Errorf("unchanged SHA fetched raw contents again: before=%d after=%d", rawAfterSuccess, rawAfterUnchangedPoll)
	}

	view = readDashboardView(t, client, endpoint)
	if view.Trusted || !strings.Contains(view.TrustWarning, "Untrusted data commit") || view.MutationsEnabled {
		t.Errorf("untrusted dashboard view = %+v", view)
	}

	fake.mu.Lock()
	fake.failRef = true
	fake.mu.Unlock()

	view = readDashboardView(t, client, endpoint)
	if !view.Stale || view.FetchError == "" || view.DataSHA != strings.Repeat("b", 40) || view.MutationsEnabled {
		t.Errorf("stale dashboard view = %+v", view)
	}

	cancel()

	if err := <-result; err != nil {
		t.Fatalf("dashboard shutdown: %v", err)
	}
}

type dashboardView struct {
	CollectedAt      string    `json:"collected_at"`
	GeneratedAt      time.Time `json:"snapshot_generated_at"`
	DataSHA          string    `json:"data_sha"`
	ScanOverdue      bool      `json:"scan_overdue"`
	Trusted          bool      `json:"trusted"`
	TrustWarning     string    `json:"trust_warning"`
	Stale            bool      `json:"stale"`
	FetchError       string    `json:"fetch_error"`
	MutationsEnabled bool      `json:"mutations_enabled"`
	Operations       []struct {
		ID    string `json:"id"`
		Label string `json:"label"`
	} `json:"operations"`
}

func readDashboardView(t *testing.T, client *http.Client, endpoint string) dashboardView {
	t.Helper()

	response, body := getDashboardResponse(t, client, endpoint)
	defer func() { _ = response.Body.Close() }()

	if response.StatusCode != http.StatusOK {
		t.Fatalf("dashboard status = %d body=%s", response.StatusCode, body)
	}

	var view dashboardView
	if err := json.Unmarshal(body, &view); err != nil {
		t.Fatalf("decode dashboard response: %v", err)
	}

	return view
}

func getDashboardResponse(t *testing.T, client *http.Client, endpoint string) (*http.Response, []byte) {
	t.Helper()

	request, err := http.NewRequestWithContext(t.Context(), http.MethodGet, endpoint, nil)
	if err != nil {
		t.Fatalf("create dashboard request: %v", err)
	}

	response, err := client.Do(request)
	if err != nil {
		t.Fatalf("GET dashboard: %v", err)
	}

	body, err := io.ReadAll(io.LimitReader(response.Body, 2<<20))
	if err != nil {
		_ = response.Body.Close()

		t.Fatalf("read dashboard response: %v", err)
	}

	return response, body
}

func writeDashboardJSON(writer http.ResponseWriter, value any) {
	_ = json.NewEncoder(writer).Encode(value) // A test client disconnect cannot be repaired by the handler.
}

type dashboardTransport struct{ target *url.URL }

func (tr dashboardTransport) RoundTrip(request *http.Request) (*http.Response, error) {
	redirected := request.Clone(request.Context())
	redirected.URL.Scheme = tr.target.Scheme
	redirected.URL.Host = tr.target.Host
	redirected.Host = tr.target.Host

	return http.DefaultTransport.RoundTrip(redirected)
}
