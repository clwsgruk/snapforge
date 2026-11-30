package httpserver

import (
	"net/http"
	"strings"
)

// HostAllowlist rejects requests whose Host header is not explicitly configured.
// Matching DNS names is case-insensitive; ports, when present, remain exact.
func HostAllowlist(hosts []string, next http.Handler) http.Handler {
	allowed := make(map[string]bool, len(hosts))
	for _, host := range hosts {
		allowed[strings.ToLower(host)] = true
	}

	return http.HandlerFunc(func(writer http.ResponseWriter, request *http.Request) {
		if !allowed[strings.ToLower(request.Host)] {
			http.Error(writer, "Dashboard host is not allowed.", http.StatusForbidden)

			return
		}

		next.ServeHTTP(writer, request)
	})
}
