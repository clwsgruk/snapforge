// Package legacy serves the temporary DBOS-backed dashboard and its mutations.
package legacy

import (
	"context"
	"crypto/subtle"
	"encoding/json"
	"net"
	"net/http"
	"net/netip"
	"strings"

	"github.com/clwsgruk/snapforge/internal/httpserver"
)

func (h *Handler) authorize(next http.HandlerFunc) http.HandlerFunc {
	capability := h.approval.DecisionCapability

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
		if err != nil || token == "" || subtle.ConstantTimeCompare([]byte(cookie.Value), []byte(token)) != 1 || !httpserver.SameOrigin(request) {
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
