package httpserver

import (
	"crypto/rand"
	"crypto/subtle"
	"encoding/hex"
	"net/http"
	"net/url"
	"strings"
)

// CSRFToken preserves the legacy dashboard's secure session token across
// polling, settings reads and tabs. Its HTTPS-only behavior is unchanged.
func CSRFToken(writer http.ResponseWriter, request *http.Request) (string, error) {
	return csrfToken(writer, request, true)
}

// CSRFTokenWithPublicURL issues a token for the direct data-branch dashboard.
// Plain loopback HTTP can store the cookie; HTTPS requests or an explicitly
// configured HTTPS public URL require Secure. Forwarded headers are ignored.
func CSRFTokenWithPublicURL(writer http.ResponseWriter, request *http.Request, publicURL string) (string, error) {
	secure := request.TLS != nil

	parsed, err := url.Parse(publicURL)
	if err == nil && parsed.Scheme == "https" {
		secure = true
	}

	return csrfToken(writer, request, secure)
}

func csrfToken(writer http.ResponseWriter, request *http.Request, secure bool) (string, error) {
	cookieCookie, cookieErr := request.Cookie("monitor_csrf")
	if cookieErr == nil && len(cookieCookie.Value) == 64 {
		_, decodeStringErr := hex.DecodeString(cookieCookie.Value)
		if decodeStringErr == nil {
			return cookieCookie.Value, nil
		}
	}

	token, err := RandomToken(32)
	if err != nil {
		return "", err
	}

	http.SetCookie(writer, &http.Cookie{Name: "monitor_csrf", Value: token, Path: "/api/v1/", Secure: secure, HttpOnly: true, SameSite: http.SameSiteStrictMode})

	return token, nil
}

// RandomToken returns a cryptographically random hex token of 2*bytes characters.
func RandomToken(bytes int) (string, error) {
	value := make([]byte, bytes)

	_, readErr := rand.Read(value)
	if readErr != nil {
		return "", readErr
	}

	return hex.EncodeToString(value), nil
}

// SameOrigin reports whether a mutation's Origin exactly matches its request host.
func SameOrigin(request *http.Request) bool {
	origin := request.Header.Get("Origin")
	if origin == "" {
		return false
	}

	parsed, err := url.Parse(origin)

	return err == nil && parsed.Host == request.Host && parsed.User == nil && parsed.Path == "" && parsed.RawQuery == "" &&
		!parsed.ForceQuery && parsed.Fragment == "" && !strings.ContainsAny(origin, "?#") && (parsed.Scheme == "https" || parsed.Scheme == "http")
}

// ValidMutationRequest checks the strict-cookie CSRF token and exact same-origin
// Origin header required by every dashboard mutation.
func ValidMutationRequest(request *http.Request) bool {
	cookie, err := request.Cookie("monitor_csrf")
	token := request.Header.Get("X-Csrf-Token")

	return err == nil && token != "" && subtle.ConstantTimeCompare([]byte(cookie.Value), []byte(token)) == 1 && SameOrigin(request)
}

// SecurityHeaders applies the dashboard's baseline browser security policy.
func SecurityHeaders(next http.Handler) http.Handler {
	return http.HandlerFunc(func(writer http.ResponseWriter, request *http.Request) {
		writer.Header().Set("X-Content-Type-Options", "nosniff")
		writer.Header().Set("Referrer-Policy", "no-referrer")
		writer.Header().Set("Content-Security-Policy", "default-src 'self'; font-src 'self' https://assets.ubuntu.com; img-src 'self' data:; style-src 'self' 'unsafe-inline'; script-src 'self'; connect-src 'self'; base-uri 'none'; frame-ancestors 'none'")
		next.ServeHTTP(writer, request)
	})
}
