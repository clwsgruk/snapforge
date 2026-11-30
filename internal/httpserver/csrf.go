package httpserver

import (
	"crypto/rand"
	"encoding/hex"
	"net/http"
	"net/url"
)

// CSRFToken preserves a session token across polling, settings reads and tabs.
// Mutations still require trusted identity, same origin and a matching header.
func CSRFToken(writer http.ResponseWriter, request *http.Request) (string, error) {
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

	http.SetCookie(writer, &http.Cookie{Name: "monitor_csrf", Value: token, Path: "/api/v1/", Secure: true, HttpOnly: true, SameSite: http.SameSiteStrictMode})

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

	return err == nil && parsed.Host == request.Host && (parsed.Scheme == "https" || parsed.Scheme == "http")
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
