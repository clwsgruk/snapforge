package httpserver

import (
	"encoding/hex"
	"net/http"
)

// csrfToken preserves a session token across polling, settings reads and tabs.
// Mutations still require trusted identity, same origin and a matching header.
func csrfToken(writer http.ResponseWriter, request *http.Request) (string, error) {
	cookieCookie, cookieErr := request.Cookie("monitor_csrf")
	if cookieErr == nil && len(cookieCookie.Value) == 64 {
		_, decodeStringErr := hex.DecodeString(cookieCookie.Value)
		if decodeStringErr == nil {
			return cookieCookie.Value, nil
		}
	}

	token, err := randomToken(32)
	if err != nil {
		return "", err
	}

	http.SetCookie(writer, &http.Cookie{Name: "monitor_csrf", Value: token, Path: "/api/v1/", Secure: true, HttpOnly: true, SameSite: http.SameSiteStrictMode})

	return token, nil
}
