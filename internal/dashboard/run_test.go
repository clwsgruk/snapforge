package dashboard

import (
	"context"
	"crypto/rand"
	"crypto/rsa"
	"crypto/x509"
	"encoding/json"
	"encoding/pem"
	"log/slog"
	"net"
	"net/http"
	"net/http/httptest"
	"net/url"
	"os"
	"testing"
	"time"

	gh "github.com/clwsgruk/snapforge/internal/github"
)

func TestDashboardServesAuthenticatedSnapshot(t *testing.T) {
	auth := authenticatedDashboardClient(t)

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

	request, err := http.NewRequestWithContext(ctx, http.MethodGet, endpoint, nil)
	if err != nil {
		t.Fatal(err)
	}

	response, err := client.Do(request)
	if err != nil {
		t.Fatal(err)
	}

	defer func() { _ = response.Body.Close() }()

	var view struct {
		CollectedAt   string `json:"collected_at"`
		GeneratedAt   string `json:"snapshot_generated_at"`
		SchemaVersion string `json:"snapshot_schema_version"`
		DataSHA       string `json:"data_sha"`
		Trusted       bool   `json:"trusted"`
	}
	if err := json.NewDecoder(response.Body).Decode(&view); err != nil {
		t.Fatalf("decode HTTP %d response: %v", response.StatusCode, err)
	}

	if response.StatusCode != http.StatusOK || view.CollectedAt != "2026-11-30T11:22:31Z" || view.GeneratedAt != "2026-11-30T12:05:00Z" ||
		view.SchemaVersion != "snapforge-dashboard-v2" || view.DataSHA != firstSHA || !view.Trusted {
		t.Errorf("HTTP %d dashboard projection = %+v", response.StatusCode, view)
	}

	cancel()

	if err := <-result; err != nil {
		t.Fatalf("dashboard shutdown: %v", err)
	}
}

func authenticatedDashboardClient(t *testing.T) *gh.AppAuth {
	t.Helper()

	fixture, err := os.ReadFile("../../fixtures/snapshot/dashboard.json")
	if err != nil {
		t.Fatalf("read dashboard fixture: %v", err)
	}

	privateKey, err := rsa.GenerateKey(rand.Reader, 2048)
	if err != nil {
		t.Fatalf("generate operator key: %v", err)
	}

	keyPEM := pem.EncodeToMemory(&pem.Block{Type: "RSA PRIVATE KEY", Bytes: x509.MarshalPKCS1PrivateKey(privateKey)})
	fake := &fakeGitHub{sha: firstSHA, trusted: true, fixture: fixture}
	mux := http.NewServeMux()
	mux.Handle("/", fake.handler(t))
	mux.HandleFunc("GET /app", func(w http.ResponseWriter, _ *http.Request) {
		writeJSON(t, w, map[string]any{"id": defaultAppID, "slug": "snapforge-operator"})
	})
	mux.HandleFunc("GET /app/installations/187507950", func(w http.ResponseWriter, _ *http.Request) {
		writeJSON(t, w, map[string]any{"id": defaultInstallID, "app_id": defaultAppID})
	})
	mux.HandleFunc("POST /app/installations/187507950/access_tokens", func(w http.ResponseWriter, _ *http.Request) {
		writeJSON(t, w, map[string]any{"token": "test-installation-token", "expires_at": time.Now().Add(time.Hour)})
	})
	mux.HandleFunc("GET /repos/clwsgruk/snapforge", func(w http.ResponseWriter, _ *http.Request) {
		writeJSON(t, w, map[string]string{"full_name": "clwsgruk/snapforge"})
	})
	gitHubServer := httptest.NewServer(mux)
	t.Cleanup(gitHubServer.Close)

	target, err := url.Parse(gitHubServer.URL)
	if err != nil {
		t.Fatalf("parse fake GitHub URL: %v", err)
	}

	auth, err := gh.NewAppAuth(gh.AppOptions{
		AppID: defaultAppID, InstallationID: defaultInstallID, Repository: defaultRepository, PrivateKey: keyPEM,
		APIURL: gitHubServer.URL, Transport: rewriteTransport{target: target},
	})
	if err != nil {
		t.Fatalf("NewAppAuth: %v", err)
	}

	return auth
}
