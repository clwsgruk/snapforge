package httpserver

import (
	"context"
	"encoding/json"
	"net/http"
	"net/http/httptest"
	"strings"
	"testing"
	"testing/fstest"
	"time"

	"github.com/clwsgruk/snapforge/internal/features/dashboard/branch"
	"github.com/clwsgruk/snapforge/internal/harness"
	"github.com/clwsgruk/snapforge/internal/snapshot"
	"hegel.dev/go/hegel"
)

type stubSnapshotReader struct {
	view         branch.View
	err          error
	currentCalls int
	cachedCalls  int
}

func (r *stubSnapshotReader) Current(context.Context) (branch.View, error) {
	r.currentCalls++

	return r.view, r.err
}

func (r *stubSnapshotReader) Cached() (branch.View, error) {
	r.cachedCalls++

	return r.view, r.err
}

func TestBranchHandlerServesSnapshotHealthAndReadOnlyMutations(t *testing.T) {
	view := branch.View{
		Snapshot: snapshot.EmptySnapshot(), SnapshotSchemaVersion: snapshot.DashboardSchemaVersion,
		ApplicationVersion: "test-revision", GeneratedAt: time.Date(2026, time.November, 30, 12, 5, 0, 0, time.UTC),
		DataSHA: strings.Repeat("a", 40), Schedule: snapshot.MonitorSchedule(), ScanOverdue: true,
		Trusted: false, TrustWarning: "Untrusted data commit; snapshot is read-only.", Stale: true,
		FetchError: "temporary GitHub failure", MutationsEnabled: false,
		Summary: branch.Summary{Health: "degraded"}, ActionItems: []harness.ActionItem{},
		Executions: []json.RawMessage{}, AuditLog: []json.RawMessage{},
	}
	view.CollectedAt = "2026-11-30T11:22:31Z"
	reader := &stubSnapshotReader{view: view}
	handler := newBranchHandler(BranchHandlerOptions{
		Reader: reader, AllowedHosts: []string{"dashboard.example"},
	}, fstest.MapFS{"index.html": {Data: []byte("embedded dashboard")}})

	request := httptest.NewRequest(http.MethodGet, "http://dashboard.example/api/v1/dashboard", nil)
	response := httptest.NewRecorder()
	handler.ServeHTTP(response, request)

	if response.Code != http.StatusOK {
		t.Fatalf("dashboard status = %d body=%s", response.Code, response.Body)
	}

	var body struct {
		CollectedAt      string            `json:"collected_at"`
		GeneratedAt      string            `json:"snapshot_generated_at"`
		Schedule         snapshot.Schedule `json:"schedule"`
		ScanOverdue      bool              `json:"scan_overdue"`
		Trusted          bool              `json:"trusted"`
		TrustWarning     string            `json:"trust_warning"`
		Stale            bool              `json:"stale"`
		MutationsEnabled bool              `json:"mutations_enabled"`
		CSRFToken        string            `json:"csrf_token"`
	}

	if err := json.Unmarshal(response.Body.Bytes(), &body); err != nil {
		t.Fatalf("decode dashboard response: %v", err)
	}

	if body.CollectedAt != view.CollectedAt || body.GeneratedAt == "" || body.Schedule.Label != "hourly at :17 UTC, best effort" ||
		!body.ScanOverdue || body.Trusted || body.TrustWarning == "" || !body.Stale || body.MutationsEnabled || body.CSRFToken == "" {
		t.Errorf("dashboard response = %+v", body)
	}

	cookies := response.Result().Cookies()
	if len(cookies) != 1 || cookies[0].Secure || !cookies[0].HttpOnly || cookies[0].SameSite != http.SameSiteStrictMode {
		t.Fatalf("plain HTTP CSRF cookies = %+v, want non-Secure strict HTTP-only", cookies)
	}

	mutation := httptest.NewRequest(http.MethodPost, "http://dashboard.example/api/v1/actions/action-1/decision", strings.NewReader(`{}`))
	mutation.Header.Set("Origin", "http://dashboard.example")
	mutation.Header.Set("X-Csrf-Token", body.CSRFToken)
	mutation.AddCookie(cookies[0])

	mutationResponse := httptest.NewRecorder()
	handler.ServeHTTP(mutationResponse, mutation)

	if mutationResponse.Code != http.StatusServiceUnavailable || !strings.Contains(mutationResponse.Body.String(), "read-only") {
		t.Errorf("read-only mutation status = %d body=%s", mutationResponse.Code, mutationResponse.Body)
	}

	forged := httptest.NewRequest(http.MethodPost, "http://dashboard.example/api/v1/actions/action-1/decision", nil)
	forgedResponse := httptest.NewRecorder()
	handler.ServeHTTP(forgedResponse, forged)

	if forgedResponse.Code != http.StatusForbidden {
		t.Errorf("mutation without CSRF status = %d, want 403", forgedResponse.Code)
	}

	assetResponse := httptest.NewRecorder()
	handler.ServeHTTP(assetResponse, httptest.NewRequest(http.MethodGet, "http://dashboard.example/findings", nil))

	if assetResponse.Code != http.StatusOK || assetResponse.Body.String() != "embedded dashboard" {
		t.Errorf("embedded UI status = %d body=%q", assetResponse.Code, assetResponse.Body.String())
	}

	healthResponse := httptest.NewRecorder()
	handler.ServeHTTP(healthResponse, httptest.NewRequest(http.MethodGet, "http://dashboard.example/api/v1/health", nil))

	if healthResponse.Code != http.StatusOK || !strings.Contains(healthResponse.Body.String(), `"stale":true`) ||
		!strings.Contains(healthResponse.Body.String(), `"trusted":false`) {
		t.Errorf("cached health status = %d body=%s", healthResponse.Code, healthResponse.Body)
	}

	if reader.currentCalls != 1 || reader.cachedCalls != 1 {
		t.Errorf("health unexpectedly polled GitHub: current=%d cached=%d", reader.currentCalls, reader.cachedCalls)
	}
}

func TestBranchHandlerDistinguishesInitialFetchFailure(t *testing.T) {
	handler := newBranchHandler(BranchHandlerOptions{
		Reader: &stubSnapshotReader{
			view: branch.View{FetchError: "GitHub unavailable"}, err: branch.ErrNoSnapshot,
		},
		AllowedHosts: []string{"dashboard.example"},
	}, fstest.MapFS{"index.html": {Data: []byte("ok")}})

	response := httptest.NewRecorder()
	handler.ServeHTTP(response, httptest.NewRequest(http.MethodGet, "http://dashboard.example/api/v1/dashboard", nil))

	if response.Code != http.StatusServiceUnavailable || !strings.Contains(response.Body.String(), "initial-fetch-failed") ||
		strings.Contains(response.Body.String(), `"stale":true`) {
		t.Errorf("initial failure status = %d body=%s", response.Code, response.Body)
	}
}

func TestBranchCSRFSecureFlagMatchesDirectTransportOrPublicURL(t *testing.T) {
	for _, testCase := range []struct {
		name      string
		target    string
		publicURL string
		forwarded string
		secure    bool
	}{
		{name: "loopback HTTP", target: "http://127.0.0.1:8080/api/v1/dashboard", secure: false},
		{name: "HTTPS request", target: "https://dashboard.example/api/v1/dashboard", secure: true},
		{name: "HTTPS public URL", target: "http://127.0.0.1:8080/api/v1/dashboard", publicURL: "https://dashboard.example", secure: true},
		{name: "forwarded proto is ignored", target: "http://127.0.0.1:8080/api/v1/dashboard", forwarded: "https", secure: false},
	} {
		t.Run(testCase.name, func(t *testing.T) {
			request := httptest.NewRequest(http.MethodGet, testCase.target, nil)
			request.Header.Set("X-Forwarded-Proto", testCase.forwarded)

			response := httptest.NewRecorder()
			if _, err := CSRFTokenWithPublicURL(response, request, testCase.publicURL); err != nil {
				t.Fatalf("CSRFTokenWithPublicURL: %v", err)
			}

			cookies := response.Result().Cookies()
			if len(cookies) != 1 || cookies[0].Secure != testCase.secure || !cookies[0].HttpOnly || cookies[0].SameSite != http.SameSiteStrictMode {
				t.Errorf("cookies = %+v, want Secure=%t with Strict HTTP-only", cookies, testCase.secure)
			}
		})
	}

	legacyResponse := httptest.NewRecorder()

	legacyRequest := httptest.NewRequest(http.MethodGet, "http://monitor.example/api/v1/dashboard", nil)
	if _, err := CSRFToken(legacyResponse, legacyRequest); err != nil {
		t.Fatalf("legacy CSRFToken: %v", err)
	}

	legacyCookies := legacyResponse.Result().Cookies()
	if len(legacyCookies) != 1 || !legacyCookies[0].Secure {
		t.Errorf("legacy HTTP cookie lost Secure behavior: %+v", legacyCookies)
	}
}

func TestHostAllowlistMatchesOnlyConfiguredHosts(t *testing.T) {
	cases := []struct {
		host    string
		allowed bool
	}{
		{host: "dashboard.example", allowed: true},
		{host: "DASHBOARD.EXAMPLE", allowed: true},
		{host: "dashboard.example.", allowed: false},
		{host: "dashboard.example:80", allowed: false},
		{host: "evil.dashboard.example", allowed: false},
		{host: "localhost:8080", allowed: true},
		{host: "localhost:8081", allowed: false},
		{host: "127.0.0.1:8080", allowed: true},
		{host: "127.0.0.1:8081", allowed: false},
		{host: "[::1]:8080", allowed: true},
		{host: "::1", allowed: false},
		{host: "", allowed: false},
	}
	allowedHosts := []string{"dashboard.example", "localhost:8080", "127.0.0.1:8080", "[::1]:8080"}

	hegel.Test(t, func(ht *hegel.T) {
		testCase := cases[hegel.Draw(ht, hegel.Integers(0, len(cases)-1))]
		called := false
		handler := HostAllowlist(allowedHosts, http.HandlerFunc(func(writer http.ResponseWriter, _ *http.Request) {
			called = true

			writer.WriteHeader(http.StatusOK)
		}))
		request := httptest.NewRequest(http.MethodGet, "http://dashboard.example/", nil)
		request.Host = testCase.host
		response := httptest.NewRecorder()
		handler.ServeHTTP(response, request)

		if (response.Code == http.StatusOK) != testCase.allowed || called != testCase.allowed {
			ht.Fatalf("host %q: status=%d called=%t, want allowed=%t", testCase.host, response.Code, called, testCase.allowed)
		}
	})
}

func TestSameOriginRejectsNonOriginURLComponents(t *testing.T) {
	hegel.Test(t, func(ht *hegel.T) {
		suffix := hegel.Draw(ht, hegel.Text().MaxSize(32))
		request := httptest.NewRequest(http.MethodPost, "https://dashboard.example/api/v1/runs", nil)
		request.Header.Set("Origin", "https://dashboard.example"+suffix)

		got := SameOrigin(request)

		want := suffix == ""
		if got != want {
			ht.Fatalf("SameOrigin suffix %q = %t, want %t", suffix, got, want)
		}
	})
}
