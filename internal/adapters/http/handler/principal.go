package handler

import (
	"context"
	"crypto/sha256"
	"encoding/hex"
	"net/http"

	"runfoundry/internal/domain/entity"
)

type principalKey struct{}

// withPrincipal records who is calling. Without an auth token the app has
// one local user. With one, everyone holding the shared token is the same
// principal, derived from (never containing) the token, so it stays stable
// across restarts but does not tell people apart.
func withPrincipal(authToken string, next http.Handler) http.Handler {
	principal := entity.LocalPrincipal
	if authToken != "" {
		sum := sha256.Sum256([]byte("runfoundry-principal:" + authToken))
		principal = "token:" + hex.EncodeToString(sum[:8])
	}
	return http.HandlerFunc(func(w http.ResponseWriter, r *http.Request) {
		next.ServeHTTP(w, r.WithContext(context.WithValue(r.Context(), principalKey{}, principal)))
	})
}

// principalOf returns the request's principal, or "" when none was set.
func principalOf(r *http.Request) string {
	principal, _ := r.Context().Value(principalKey{}).(string)
	return principal
}
