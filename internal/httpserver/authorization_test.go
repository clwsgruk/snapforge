package httpserver

import (
	"encoding/json"
	"log/slog"
	stdhttp "net/http"
	"net/http/httptest"
	"net/netip"
	"strings"
	"testing"
	"testing/fstest"

	"github.com/clwsgruk/snapforge/internal/features/dashboard"
	"github.com/clwsgruk/snapforge/internal/snapshot"
)

func TestDashboardMutationAuthorizationRejections(t *testing.T) {
	for _, test := range []struct {
		name             string
		remote           string
		identity         string
		origin           string
		token            string
		cookie           string
		noControl        bool
		noApprover       bool
		noIdentityHeader bool
		noTrustedProxies bool
		wantStatus       int
		wantError        string
	}{
		{
			name:       "no control",
			noControl:  true,
			wantStatus: stdhttp.StatusServiceUnavailable,
			wantError:  "Dashboard mutations are not configured.",
		},
		{
			name:       "no approver",
			noApprover: true,
			wantStatus: stdhttp.StatusServiceUnavailable,
			wantError:  "Dashboard mutations are not configured.",
		},
		{
			name:             "no identity header",
			noIdentityHeader: true,
			wantStatus:       stdhttp.StatusServiceUnavailable,
			wantError:        "Dashboard mutations are not configured.",
		},
		{
			name:             "no trusted proxies",
			noTrustedProxies: true,
			wantStatus:       stdhttp.StatusServiceUnavailable,
			wantError:        "Dashboard mutations are not configured.",
		},
		{
			name:       "untrusted proxy",
			remote:     "192.0.2.1:1234",
			identity:   "jon@example.com",
			origin:     "https://monitor.example",
			token:      "token",
			cookie:     "token",
			wantStatus: stdhttp.StatusForbidden,
			wantError:  "Request did not arrive through a trusted identity proxy.",
		},
		{
			name:       "malformed remote address",
			remote:     "invalid",
			wantStatus: stdhttp.StatusForbidden,
			wantError:  "Request did not arrive through a trusted identity proxy.",
		},
		{
			name:       "wrong identity",
			remote:     "127.0.0.1:1234",
			identity:   "intruder@example.com",
			wantStatus: stdhttp.StatusForbidden,
			wantError:  "This dashboard identity cannot approve actions.",
		},
		{
			name:       "missing identity",
			remote:     "127.0.0.1:1234",
			wantStatus: stdhttp.StatusForbidden,
			wantError:  "This dashboard identity cannot approve actions.",
		},
		{
			name:       "missing cookie",
			remote:     "127.0.0.1:1234",
			identity:   "jon@example.com",
			origin:     "https://monitor.example",
			token:      "token",
			wantStatus: stdhttp.StatusForbidden,
			wantError:  "Dashboard request verification failed.",
		},
		{
			name:       "missing token",
			remote:     "127.0.0.1:1234",
			identity:   "jon@example.com",
			origin:     "https://monitor.example",
			cookie:     "token",
			wantStatus: stdhttp.StatusForbidden,
			wantError:  "Dashboard request verification failed.",
		},
		{
			name:       "mismatched token",
			remote:     "127.0.0.1:1234",
			identity:   "jon@example.com",
			origin:     "https://monitor.example",
			cookie:     "token",
			token:      "wrong",
			wantStatus: stdhttp.StatusForbidden,
			wantError:  "Dashboard request verification failed.",
		},
		{
			name:       "missing origin",
			remote:     "127.0.0.1:1234",
			identity:   "jon@example.com",
			cookie:     "token",
			token:      "token",
			wantStatus: stdhttp.StatusForbidden,
			wantError:  "Dashboard request verification failed.",
		},
		{
			name:       "foreign origin",
			remote:     "127.0.0.1:1234",
			identity:   "jon@example.com",
			origin:     "https://foreign.example",
			cookie:     "token",
			token:      "token",
			wantStatus: stdhttp.StatusForbidden,
			wantError:  "Dashboard request verification failed.",
		},
		{
			name:       "malformed origin",
			remote:     "127.0.0.1:1234",
			identity:   "jon@example.com",
			origin:     "://invalid",
			cookie:     "token",
			token:      "token",
			wantStatus: stdhttp.StatusForbidden,
			wantError:  "Dashboard request verification failed.",
		},
		{
			name:       "unsupported origin scheme",
			remote:     "127.0.0.1:1234",
			identity:   "jon@example.com",
			origin:     "ftp://monitor.example",
			cookie:     "token",
			token:      "token",
			wantStatus: stdhttp.StatusForbidden,
			wantError:  "Dashboard request verification failed.",
		},
	} {
		t.Run(test.name, func(t *testing.T) {
			control, decisions := &fakeControl{}, &fakeDecisions{}

			approval := ApprovalConfig{Approver: "jon@example.com", IdentityHeader: "Tailscale-User-Login", TrustedProxies: []netip.Prefix{netip.MustParsePrefix("127.0.0.1/32")}}
			if test.noApprover {
				approval.Approver = ""
			}

			if test.noIdentityHeader {
				approval.IdentityHeader = ""
			}

			if test.noTrustedProxies {
				approval.TrustedProxies = nil
			}

			options := ControlHandlerOptions{Dashboard: dashboard.New(repository{snapshot: snapshot.EmptySnapshot()}), Control: control, Decisions: decisions, Approval: approval, Logger: slog.New(slog.DiscardHandler)}
			if test.noControl {
				options.Control = nil
			}

			handler := newControlHandler(options, fstest.MapFS{"index.html": {Data: []byte("ok")}})

			for _, route := range []struct{ method, path string }{
				{method: stdhttp.MethodPost, path: "/api/v1/runs"},
				{method: stdhttp.MethodPost, path: "/api/v1/repositories/snapcrafters/example/scans"},
				{method: stdhttp.MethodPost, path: "/api/v1/executions/example/cancel"},
				{method: stdhttp.MethodPost, path: "/api/v1/executions/example/rerun"},
				{method: stdhttp.MethodPost, path: "/api/v1/executions/example/retry-remediation"},
				{method: stdhttp.MethodPost, path: "/api/v1/actions/example/decision"},
				{method: stdhttp.MethodPatch, path: "/api/v1/configuration"},
			} {
				request := httptest.NewRequest(route.method, "https://monitor.example"+route.path, nil)
				request.RemoteAddr = test.remote
				request.Header.Set("Tailscale-User-Login", test.identity)
				request.Header.Set("Origin", test.origin)
				request.Header.Set("X-Csrf-Token", test.token)

				if test.cookie != "" {
					request.AddCookie(&stdhttp.Cookie{Name: "monitor_csrf", Value: test.cookie})
				}

				response := httptest.NewRecorder()
				handler.ServeHTTP(response, request)

				if response.Code != test.wantStatus {
					t.Errorf("%s status = %d, want %d", route.path, response.Code, test.wantStatus)
				}

				var body struct {
					Error string `json:"error"`
				}
				if err := json.Unmarshal(response.Body.Bytes(), &body); err != nil {
					t.Fatalf("%s decode rejection: %v", route.path, err)
				}

				if body.Error != test.wantError {
					t.Errorf("%s error = %q, want %q", route.path, body.Error, test.wantError)
				}
			}

			if control.discoveries != 0 || control.scans != 0 || control.reruns != 0 || control.cancellations != 0 || len(decisions.decisions) != 0 {
				t.Errorf("rejected requests mutated control=%+v decisions=%v", control, decisions.decisions)
			}
		})
	}
}

func TestDashboardCapabilityAuthorization(t *testing.T) {
	const (
		capability        = "example.com/cap/staging-approve"
		granted           = `{"` + capability + `":[{}]}`
		decisionPath      = "/api/v1/actions/example/decision"
		configurationPath = "/api/v1/configuration"
	)

	for _, test := range []struct {
		name, path, remote, header, token string
		want                              int
	}{
		{"granted", decisionPath, "127.0.0.1:1234", granted, "token", stdhttp.StatusAccepted},
		{"configuration update", configurationPath, "127.0.0.1:1234", granted, "token", stdhttp.StatusOK},
		{"configuration missing CSRF token", configurationPath, "127.0.0.1:1234", granted, "", stdhttp.StatusForbidden},
		{"untrusted proxy", decisionPath, "192.0.2.1:1234", granted, "token", stdhttp.StatusForbidden},
		{"missing CSRF token", decisionPath, "127.0.0.1:1234", granted, "", stdhttp.StatusForbidden},
		{"different capability", decisionPath, "127.0.0.1:1234", `{"example.com/cap/other":[{}]}`, "token", stdhttp.StatusForbidden},
		{"malformed header", decisionPath, "127.0.0.1:1234", "{", "token", stdhttp.StatusForbidden},
	} {
		t.Run(test.name, func(t *testing.T) {
			decisions, config := &fakeDecisions{}, &csrfConfiguration{}
			handler := newControlHandler(ControlHandlerOptions{
				Dashboard: dashboard.New(repository{snapshot: snapshot.EmptySnapshot()}),
				Control:   &fakeControl{}, Decisions: decisions, Configuration: config,
				Approval: ApprovalConfig{
					Approver: "jon@example.com", IdentityHeader: "Tailscale-User-Login",
					DecisionCapability: capability, TrustedProxies: []netip.Prefix{netip.MustParsePrefix("127.0.0.1/32")},
				},
				Logger: slog.New(slog.DiscardHandler),
			}, fstest.MapFS{"index.html": {Data: []byte("ok")}})

			method, body := stdhttp.MethodPost, `{"state":"approved"}`
			if test.path == configurationPath {
				method, body = stdhttp.MethodPatch, `{"revision":0,"changes":{}}`
			}

			request := httptest.NewRequest(method, "https://monitor.example"+test.path, strings.NewReader(body))
			request.RemoteAddr = test.remote
			request.Header.Set("Origin", "https://monitor.example")
			request.Header.Set("Tailscale-App-Capabilities", test.header)
			request.Header.Set("X-Csrf-Token", test.token)
			request.AddCookie(&stdhttp.Cookie{Name: "monitor_csrf", Value: "token"})

			response := httptest.NewRecorder()
			handler.ServeHTTP(response, request)

			if response.Code != test.want {
				t.Fatalf("status = %d, want %d, body = %s", response.Code, test.want, response.Body)
			}

			wantUpdates := 0
			if test.want == stdhttp.StatusOK {
				wantUpdates = 1
			}

			if config.updates != wantUpdates {
				t.Fatalf("configuration updates = %d, want %d", config.updates, wantUpdates)
			}

			if test.want == stdhttp.StatusAccepted {
				if len(decisions.decisions) != 1 || decisions.decisions[0].Actor != "tailscale-capability:"+capability {
					t.Fatalf("decisions = %+v", decisions.decisions)
				}
			} else if len(decisions.decisions) != 0 {
				t.Fatalf("rejected request recorded decisions: %+v", decisions.decisions)
			}
		})
	}
}
