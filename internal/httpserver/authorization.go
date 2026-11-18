package httpserver

import (
	"context"
	"crypto/rand"
	"crypto/subtle"
	"encoding/hex"
	"encoding/json"
	"net"
	"net/http"
	"net/netip"
	"net/url"
	"strings"
)

func (h *Handler) authorize(next http.HandlerFunc) http.HandlerFunc {
	return h.authorizeMutation(next, "")
}

func (h *Handler) authorizeMutation(next http.HandlerFunc, capability string) http.HandlerFunc {
	return func(writer http.ResponseWriter, request *http.Request) {
		if h.control == nil || (h.approval.Approver == "" && capability == "") || h.approval.IdentityHeader == "" || len(h.approval.TrustedProxies) == 0 {
			writeJSON(writer, http.StatusServiceUnavailable, map[string]string{"error": "Dashboard mutations are not configured."})

			return
		}

		if !h.trustedProxy(request.RemoteAddr) {
			writeJSON(writer, http.StatusForbidden, map[string]string{"error": "Request did not arrive through a trusted identity proxy."})

			return
		}

		actor := strings.TrimSpace(request.Header.Get(h.approval.IdentityHeader))
		if actor == "" || actor != h.approval.Approver {
			actor = capabilityActor(request, capability)
		}

		if actor == "" {
			writeJSON(writer, http.StatusForbidden, map[string]string{"error": "This dashboard identity cannot approve actions."})

			return
		}

		cookie, err := request.Cookie("monitor_csrf")

		token := request.Header.Get("X-Csrf-Token")
		if err != nil || token == "" || subtle.ConstantTimeCompare([]byte(cookie.Value), []byte(token)) != 1 || !sameOrigin(request) {
			writeJSON(writer, http.StatusForbidden, map[string]string{"error": "Dashboard request verification failed."})

			return
		}

		next(writer, request.WithContext(context.WithValue(request.Context(), actorContextKey{}, actor)))
	}
}

func capabilityActor(request *http.Request, capability string) string {
	if capability == "" {
		return ""
	}

	var grants map[string][]json.RawMessage

	err := json.Unmarshal([]byte(request.Header.Get("Tailscale-App-Capabilities")), &grants)
	if err != nil || len(grants[capability]) == 0 {
		return ""
	}

	return "tailscale-capability:" + capability
}

func (h *Handler) trustedProxy(remoteAddress string) bool {
	host, _, err := net.SplitHostPort(remoteAddress)
	if err != nil {
		host = remoteAddress
	}

	address, err := netip.ParseAddr(host)
	if err != nil {
		return false
	}

	for _, prefix := range h.approval.TrustedProxies {
		if prefix.Contains(address) {
			return true
		}
	}

	return false
}

func randomToken(bytes int) (string, error) {
	value := make([]byte, bytes)

	_, readErr := rand.Read(value)
	if readErr != nil {
		return "", readErr
	}

	return hex.EncodeToString(value), nil
}

func sameOrigin(request *http.Request) bool {
	origin := request.Header.Get("Origin")
	if origin == "" {
		return false
	}

	parsed, err := url.Parse(origin)

	return err == nil && parsed.Host == request.Host && (parsed.Scheme == "https" || parsed.Scheme == "http")
}

func securityHeaders(next http.Handler) http.Handler {
	return http.HandlerFunc(func(writer http.ResponseWriter, request *http.Request) {
		writer.Header().Set("X-Content-Type-Options", "nosniff")
		writer.Header().Set("Referrer-Policy", "no-referrer")
		writer.Header().Set("Content-Security-Policy", "default-src 'self'; font-src 'self' https://assets.ubuntu.com; img-src 'self' data:; style-src 'self' 'unsafe-inline'; script-src 'self'; connect-src 'self'; base-uri 'none'; frame-ancestors 'none'")
		next.ServeHTTP(writer, request)
	})
}
