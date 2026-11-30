package legacy

import (
	"context"
	"encoding/json"
	"log/slog"
	"net/http"
	"net/http/httptest"
	"net/netip"
	"strings"
	"testing"
	"testing/fstest"

	"github.com/clwsgruk/snapforge/internal/features/configuration"
	"github.com/clwsgruk/snapforge/internal/features/dashboard"
	"github.com/clwsgruk/snapforge/internal/httpserver"
	"github.com/clwsgruk/snapforge/internal/snapshot"
)

type csrfConfiguration struct{ updates int }

func (*csrfConfiguration) Snapshot() configuration.Snapshot { return configuration.Snapshot{} }
func (c *csrfConfiguration) Update(context.Context, configuration.Update) (configuration.Snapshot, error) {
	c.updates++

	return configuration.Snapshot{}, nil
}

func TestCSRFTokenSurvivesDashboardAndConfigurationReads(t *testing.T) {
	config := &csrfConfiguration{}
	handler := newControlHandler(ControlHandlerOptions{
		Dashboard: dashboard.New(repository{snapshot: snapshot.EmptySnapshot()}), Control: &fakeControl{}, Configuration: config,
		Approval: ApprovalConfig{Approver: "jon@example.com", IdentityHeader: "Tailscale-User-Login", TrustedProxies: []netip.Prefix{netip.MustParsePrefix("127.0.0.1/32")}},
		Logger:   slog.New(slog.DiscardHandler),
	}, fstest.MapFS{"index.html": {Data: []byte("ok")}})

	var (
		cookie     *http.Cookie
		firstToken string
	)

	for _, path := range []string{"configuration", "dashboard", "configuration", "dashboard"} {
		request := httptest.NewRequest(http.MethodGet, "https://monitor.example/api/v1/"+path, nil)
		if cookie != nil {
			request.AddCookie(cookie)
		}

		response := httptest.NewRecorder()
		handler.ServeHTTP(response, request)

		var body struct {
			Token string `json:"csrf_token"`
		}

		unmarshalErr := json.Unmarshal(response.Body.Bytes(), &body)
		if unmarshalErr != nil || response.Code != http.StatusOK || body.Token == "" {
			t.Fatalf("read %s: status=%d body=%s err=%v", path, response.Code, response.Body, unmarshalErr)
		}

		cookies := response.Result().Cookies()
		if cookie == nil {
			if len(cookies) != 1 || !cookies[0].Secure || !cookies[0].HttpOnly || cookies[0].SameSite != http.SameSiteStrictMode {
				t.Fatalf("initial CSRF cookie=%+v, want secure strict HTTP-only cookie", cookies)
			}

			cookie, firstToken = cookies[0], body.Token
		} else if body.Token != firstToken || len(cookies) != 0 {
			t.Fatalf("%s rotated token: token=%q cookies=%v", path, body.Token, cookies)
		}
	}

	request := httptest.NewRequest(http.MethodPatch, "https://monitor.example/api/v1/configuration", strings.NewReader(`{"revision":0,"changes":{}}`))
	request.RemoteAddr = "127.0.0.1:1234"
	request.Header.Set("Origin", "https://monitor.example")
	request.Header.Set("Tailscale-User-Login", "jon@example.com")
	request.Header.Set("X-Csrf-Token", firstToken)
	request.AddCookie(cookie)

	response := httptest.NewRecorder()
	handler.ServeHTTP(response, request)

	if response.Code != http.StatusOK || config.updates != 1 {
		t.Fatalf("save after polling: status=%d updates=%d body=%s", response.Code, config.updates, response.Body)
	}
}

func TestCSRFReplacesMalformedCookies(t *testing.T) {
	for _, value := range []string{"short", strings.Repeat("z", 64)} {
		request := httptest.NewRequest(http.MethodGet, "https://monitor.example/api/v1/dashboard", nil)
		request.AddCookie(&http.Cookie{Name: "monitor_csrf", Value: value})

		response := httptest.NewRecorder()

		token, err := httpserver.CSRFToken(response, request)
		if err != nil || len(token) != 64 || token == value || len(response.Result().Cookies()) != 1 {
			t.Fatalf("replace malformed cookie: token=%q err=%v headers=%v", token, err, response.Header())
		}
	}
}
