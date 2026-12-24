package handler

import (
	"context"
	"crypto/sha256"
	"encoding/hex"
	"net/http"
	"time"

	"runfoundry/internal/adapters/localsession"
	"runfoundry/internal/domain/entity"
)

type principalKey struct{}

// withPrincipal records who is calling, from credentials only:
//
//   - With an auth token, requireAuthToken has checked it, and everyone
//     holding the token is one principal, derived from (never containing)
//     the token, so it stays stable across restarts.
//   - Without one, the OS user's browser is entity.LocalPrincipal when it
//     presents the local session cookie (see localsession). Any other
//     request - another local user, a script, a page on another site - has
//     no principal, so it cannot change preferences or supervise runs.
//
// sessionKey nil (no token) means nobody is authenticated.
func withPrincipal(authToken string, sessionKey []byte, next http.Handler) http.Handler {
	if authToken != "" {
		sum := sha256.Sum256([]byte("runfoundry-principal:" + authToken))
		principal := "token:" + hex.EncodeToString(sum[:8])
		return http.HandlerFunc(func(w http.ResponseWriter, r *http.Request) {
			next.ServeHTTP(w, r.WithContext(context.WithValue(r.Context(), principalKey{}, principal)))
		})
	}
	return http.HandlerFunc(func(w http.ResponseWriter, r *http.Request) {
		if cookie, err := r.Cookie(localsession.CookieName); err == nil && localsession.ValidCookie(sessionKey, cookie.Value) {
			r = r.WithContext(context.WithValue(r.Context(), principalKey{}, entity.LocalPrincipal))
		}
		next.ServeHTTP(w, r)
	})
}

// principalOf returns the request's principal, or "" when none was set.
func principalOf(r *http.Request) string {
	principal, _ := r.Context().Value(principalKey{}).(string)
	return principal
}

// localLogin exchanges a fresh sign-in code (from runfoundry open) for the
// local session cookie and goes to the app.
func localLogin(sessionKey []byte, now func() time.Time) http.HandlerFunc {
	return func(w http.ResponseWriter, r *http.Request) {
		if !localsession.ValidLoginCode(sessionKey, r.URL.Query().Get("code"), now()) {
			w.Header().Set("Cache-Control", "no-store")
			http.Error(w, "This sign-in link is invalid or has expired. Run `runfoundry open` in a terminal for a new one.", http.StatusUnauthorized)
			return
		}
		http.SetCookie(w, &http.Cookie{
			Name: localsession.CookieName, Value: localsession.CookieValue(sessionKey), Path: "/",
			MaxAge: int((30 * 24 * time.Hour).Seconds()), HttpOnly: true, SameSite: http.SameSiteStrictMode,
		})
		w.Header().Set("Cache-Control", "no-store")
		// Drop the code from the address bar and history.
		http.Redirect(w, r, "/", http.StatusSeeOther)
	}
}
