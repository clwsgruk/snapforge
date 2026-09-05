package httpserver

import (
	"encoding/hex"
	"net/http"
)

// csrfToken preserves a session token across polling, settings reads and tabs.
// Mutations still require trusted identity, same origin and a matching header.
func csrfToken(writer http.ResponseWriter, request *http.Request) (string, error) {
	if cookie, err := request.Cookie("monitor_csrf"); err == nil && len(cookie.Value) == 64 {
		if _, err := hex.DecodeString(cookie.Value); err == nil {
			return cookie.Value, nil
		}
	}
	token, err := randomToken(32)
	if err != nil {
		return "", err
	}
	http.SetCookie(writer, &http.Cookie{Name: "monitor_csrf", Value: token, Path: "/api/v1/", Secure: true, HttpOnly: true, SameSite: http.SameSiteStrictMode})
	return token, nil
}
