package handler

import (
	"context"
	"crypto/rand"
	"crypto/subtle"
	"encoding/hex"
	"errors"
	"net"
	"net/http"
	"regexp"
	"strings"

	"runfoundry/internal/domain/entity"
)

// Route access in multi-user mode. Every registered route must appear in
// routeRules (TestEveryRouteHasAnAccessRule enforces it); a request whose
// route has no rule is refused, so a new endpoint is never reachable by
// accident. The legacy modes keep their unrestricted access.

const (
	// rulePublic routes need no principal (sign-in, setup, the app shell).
	rulePublic = "public"
	// ruleAuthenticated routes need any principal; the handler or service
	// checks finer permissions.
	ruleAuthenticated = "authenticated"
)

// routeRules maps each route pattern to rulePublic, ruleAuthenticated or
// the permission it needs.
var routeRules = map[string]string{
	"/":     rulePublic, // the Vue app; it signs in through the API
	"/api/": ruleAuthenticated,

	"GET /api/auth/mode":             rulePublic,
	"POST /api/auth/login":           rulePublic,
	"POST /api/auth/setup":           rulePublic,
	"POST /api/auth/reset":           rulePublic,
	"POST /api/auth/logout":          ruleAuthenticated,
	"GET /api/auth/me":               ruleAuthenticated,
	"PUT /api/auth/password":         string(entity.PermCredentialsSelfManage),
	"GET /api/auth/sessions":         string(entity.PermCredentialsSelfManage),
	"DELETE /api/auth/sessions/{id}": string(entity.PermCredentialsSelfManage),
	"GET /api/auth/tokens":           string(entity.PermCredentialsSelfManage),
	"POST /api/auth/tokens":          string(entity.PermCredentialsSelfManage),
	"DELETE /api/auth/tokens/{id}":   string(entity.PermCredentialsSelfManage),

	"GET /api/users":                       string(entity.PermUsersRead),
	"POST /api/users":                      string(entity.PermUsersManage),
	"GET /api/users/{id}":                  string(entity.PermUsersRead),
	"PATCH /api/users/{id}":                string(entity.PermUsersManage),
	"POST /api/users/{id}/password-reset":  string(entity.PermUsersManage),
	"POST /api/users/{id}/revoke-sessions": string(entity.PermSessionsManage),
	"GET /api/roles":                       ruleAuthenticated,
	"GET /api/security/audit":              string(entity.PermSecurityAuditRead),

	"GET /api/info":               ruleAuthenticated,
	"GET /api/providers":          string(entity.PermRunsRead),
	"GET /api/agent-setup/detect": string(entity.PermRunsRead),
	"GET /api/integrations":       string(entity.PermRunsRead),
	"GET /api/artifacts":          string(entity.PermRunsRead),
	"GET /api/folders":            string(entity.PermRunsStart), // browses the server's file system

	// Workflows are executable configuration: changing them is policy work.
	"GET /api/workflows":                         string(entity.PermRunsRead),
	"POST /api/workflows":                        string(entity.PermPolicyWrite),
	"POST /api/workflows/draft":                  string(entity.PermPolicyWrite),
	"GET /api/workflows/{id}":                    string(entity.PermRunsRead),
	"DELETE /api/workflows/{id}":                 string(entity.PermPolicyWrite),
	"GET /api/workflows/{id}/definition":         string(entity.PermRunsRead),
	"GET /api/workflows/{id}/estimates":          string(entity.PermRunsRead),
	"PUT /api/workflows/{id}/definition":         string(entity.PermPolicyWrite),
	"GET /api/skills":                            string(entity.PermRunsRead),
	"GET /api/skills/{name}":                     string(entity.PermRunsRead),
	"PUT /api/skills/{name}":                     string(entity.PermPolicyWrite),
	"DELETE /api/skills/{name}":                  string(entity.PermPolicyWrite),
	"GET /api/scripts":                           string(entity.PermRunsRead),
	"GET /api/scripts/{name}":                    string(entity.PermRunsRead),
	"PUT /api/scripts/{name}":                    string(entity.PermPolicyWrite),
	"DELETE /api/scripts/{name}":                 string(entity.PermPolicyWrite),
	"GET /api/profiles":                          string(entity.PermRunsRead),
	"PUT /api/profiles/{provider}/{name}":        string(entity.PermUsersManage), // provider accounts are platform settings
	"DELETE /api/profiles/{provider}/{name}":     string(entity.PermUsersManage),
	"GET /api/profiles/{provider}/{name}/status": string(entity.PermRunsRead),
	"GET /api/github/account":                    string(entity.PermRunsRead),
	"GET /api/github/accounts":                   string(entity.PermRunsRead),
	"GET /api/github/owners":                     string(entity.PermRunsRead),
	"GET /api/github/repos":                      string(entity.PermRunsRead),
	"GET /api/github/pulls":                      string(entity.PermRunsRead),
	"GET /api/jira/account":                      string(entity.PermRunsRead),
	"GET /api/jira/projects":                     string(entity.PermRunsRead),
	"GET /api/integrations/signal/status":        string(entity.PermRunsRead),
	"GET /api/integrations/signal/groups":        string(entity.PermRunsRead),
	"POST /api/integrations/signal/test":         string(entity.PermUsersManage),
	"GET /api/models":                            string(entity.PermRunsRead),
	"GET /api/preferences/model":                 string(entity.PermRunsRead),
	"PUT /api/preferences/model":                 string(entity.PermRunsRead), // personal preference
	"DELETE /api/preferences/model":              string(entity.PermRunsRead),
	"GET /api/metrics":                           string(entity.PermSecurityAuditRead),

	"GET /api/runs":                string(entity.PermRunsRead),
	"POST /api/runs":               string(entity.PermRunsStart),
	"GET /api/runs/{id}":           string(entity.PermRunsRead),
	"POST /api/runs/{id}/cancel":   string(entity.PermSupervisionStop),
	"POST /api/runs/{id}/pause":    string(entity.PermSupervisionStop),
	"POST /api/runs/{id}/resume":   string(entity.PermSupervisionResume),
	"POST /api/runs/{id}/retry":    string(entity.PermSupervisionRetry),
	"POST /api/runs/{id}/continue": string(entity.PermSupervisionContinue),
	"POST /api/runs/{id}/revise":   string(entity.PermSupervisionRetry),
	// Saving a run's fix steps changes its workflow: policy work.
	"POST /api/runs/{id}/fixes/promote": string(entity.PermPolicyWrite),
	"GET /api/runs/{id}/events":         string(entity.PermRunsRead),
	"GET /api/runs/{id}/export":         string(entity.PermRunsRead),

	"POST /api/runs/{id}/supervise":            string(entity.PermSupervisionActivate),
	"GET /api/runs/{id}/supervision":           string(entity.PermSupervisionRead),
	"POST /api/runs/{id}/supervision/retry":    string(entity.PermSupervisionRetry),
	"POST /api/supervision/validate":           string(entity.PermPolicyRead),
	"GET /api/runs/{id}/supervision/execution": string(entity.PermSupervisionRead),
	"GET /api/runs/{id}/supervision/decisions": string(entity.PermSupervisionRead),
	// The command decides the permission; the service checks it against
	// the execution's current state.
	"POST /api/runs/{id}/supervision/commands": string(entity.PermSupervisionRead),

	"GET /api/chats":                  string(entity.PermRunsRead),
	"POST /api/chats":                 string(entity.PermRunsStart),
	"GET /api/chats/{id}":             string(entity.PermRunsRead),
	"GET /api/chats/{id}/events":      string(entity.PermRunsRead),
	"POST /api/chats/{id}/messages":   string(entity.PermRunsStart),
	"POST /api/chats/{id}/cancel":     string(entity.PermRunsStart),
	"PUT /api/chats/{id}/run":         string(entity.PermRunsStart),
	"DELETE /api/chats/{id}/run":      string(entity.PermRunsStart),
	"GET /api/chats/{id}/supervision": string(entity.PermPolicyRead),
	"PUT /api/chats/{id}/supervision": string(entity.PermPolicyWrite),
}

// SessionCookieName holds a multi-user browser session secret.
const SessionCookieName = "runfoundry_session"

type credentialKey struct{}

// credential is how the request authenticated, kept for event streams
// to revalidate.
type credential struct {
	secret string
	cookie bool
}

var requestIDPattern = regexp.MustCompile(`^[A-Za-z0-9._:-]{1,64}$`)

func requestID(r *http.Request) string {
	if id := r.Header.Get("X-Request-ID"); requestIDPattern.MatchString(id) {
		return id
	}
	var b [8]byte
	rand.Read(b[:])
	return hex.EncodeToString(b[:])
}

func safeMethod(method string) bool {
	return method == http.MethodGet || method == http.MethodHead || method == http.MethodOptions
}

// withIdentity authenticates multi-user requests and enforces routeRules.
// Legacy credentials (the shared token and the local session cookie) are
// not accepted here.
func (h *handler) withIdentity(mux *http.ServeMux) http.Handler {
	return http.HandlerFunc(func(w http.ResponseWriter, r *http.Request) {
		id := requestID(r)
		w.Header().Set("X-Request-ID", id)
		r = r.WithContext(entity.WithRequestID(r.Context(), id))
		if !strings.HasPrefix(r.URL.Path, "/api/") {
			mux.ServeHTTP(w, r)
			return
		}
		_, pattern := mux.Handler(r)
		if pattern == "" {
			pattern = "/api/" // 404 and 405 answers
		}
		rule, known := routeRules[pattern]
		if !known {
			writeAPIError(w, http.StatusForbidden, codeActionForbidden, "this endpoint is not available in multi-user mode")
			return
		}
		principal, cred, err := h.authenticate(r)
		switch {
		case err == nil:
		case errors.Is(err, entity.ErrAuthUnavailable):
			apiError(w, err)
			return
		case rule == rulePublic:
			principal = nil
		case errors.Is(err, entity.ErrSessionExpired):
			clearSessionCookie(w, r)
			apiError(w, err)
			return
		default:
			multiUserUnauthenticated(w)
			return
		}
		if principal == nil && rule != rulePublic {
			multiUserUnauthenticated(w)
			return
		}
		ctx := r.Context()
		if principal != nil {
			if cred.cookie && !safeMethod(r.Method) && rule != rulePublic &&
				subtle.ConstantTimeCompare([]byte(r.Header.Get("X-CSRF-Token")), []byte(principal.CSRFToken)) != 1 {
				apiError(w, entity.ErrCSRFInvalid)
				return
			}
			if rule != rulePublic && rule != ruleAuthenticated {
				if err := h.identity.Authorize(ctx, *principal, entity.Permission(rule), "route", pattern); err != nil {
					apiError(w, err)
					return
				}
			}
			ctx = entity.WithPrincipal(ctx, *principal)
			ctx = context.WithValue(ctx, principalKey{}, principal.ID)
			ctx = context.WithValue(ctx, credentialKey{}, cred)
		}
		mux.ServeHTTP(w, r.WithContext(ctx))
	})
}

// authenticate reads a personal token from Authorization or a session
// from the cookie. It returns nil without either.
func (h *handler) authenticate(r *http.Request) (*entity.Principal, credential, error) {
	if header := r.Header.Get("Authorization"); header != "" {
		secret, ok := strings.CutPrefix(header, "Bearer ")
		if !ok {
			return nil, credential{}, entity.ErrUnauthenticated
		}
		p, err := h.identity.AuthenticateToken(r.Context(), strings.TrimSpace(secret))
		if err != nil {
			return nil, credential{}, err
		}
		return &p, credential{secret: strings.TrimSpace(secret)}, nil
	}
	cookie, err := r.Cookie(SessionCookieName)
	if err != nil || cookie.Value == "" {
		return nil, credential{}, entity.ErrUnauthenticated
	}
	p, err := h.identity.Authenticate(r.Context(), cookie.Value)
	if err != nil {
		return nil, credential{}, err
	}
	return &p, credential{secret: cookie.Value, cookie: true}, nil
}

// withLegacyPrincipal gives the legacy principal (full access, as before)
// a typed form, so the same permission-aware code serves every mode.
func withLegacyPrincipal(next http.Handler) http.Handler {
	return http.HandlerFunc(func(w http.ResponseWriter, r *http.Request) {
		if id := principalOf(r); id != "" {
			r = r.WithContext(entity.WithPrincipal(r.Context(), entity.LegacyPrincipal(id)))
		}
		next.ServeHTTP(w, r)
	})
}

// callerOf returns the request's typed principal, if any.
func callerOf(r *http.Request) (entity.Principal, bool) {
	return entity.PrincipalFrom(r.Context())
}

// permit checks a permission a route's rule does not cover (for example
// an inline policy on a start request) and answers 403 when missing.
func (h *handler) permit(w http.ResponseWriter, r *http.Request, permission entity.Permission, resourceType, resourceID string) bool {
	caller, ok := callerOf(r)
	if !ok {
		return true // no identities: the legacy checks apply
	}
	var err error
	if h.identity != nil {
		err = h.identity.Authorize(r.Context(), caller, permission, resourceType, resourceID)
	} else if !caller.Can(permission) {
		err = entity.ErrPermissionDenied
	}
	if err != nil {
		apiError(w, err)
		return false
	}
	return true
}

// secureRequest reports whether the browser reached the server over
// HTTPS (directly or through a proxy). Remote clients always get Secure
// cookies, so a multi-user deployment works remotely only behind HTTPS.
func secureRequest(r *http.Request) bool {
	if r.TLS != nil || strings.EqualFold(r.Header.Get("X-Forwarded-Proto"), "https") {
		return true
	}
	host, _, err := net.SplitHostPort(r.RemoteAddr)
	if err != nil {
		host = r.RemoteAddr
	}
	ip := net.ParseIP(host)
	return ip == nil || !ip.IsLoopback()
}

func setSessionCookie(w http.ResponseWriter, r *http.Request, secret string, maxAge int) {
	http.SetCookie(w, &http.Cookie{Name: SessionCookieName, Value: secret, Path: "/", MaxAge: maxAge, HttpOnly: true,
		Secure: secureRequest(r), SameSite: http.SameSiteStrictMode})
}

func clearSessionCookie(w http.ResponseWriter, r *http.Request) {
	http.SetCookie(w, &http.Cookie{Name: SessionCookieName, Value: "", Path: "/", MaxAge: -1, HttpOnly: true,
		Secure: secureRequest(r), SameSite: http.SameSiteStrictMode})
}

// multiUserUnauthenticated answers 401 with multi-user guidance: the local
// sign-in link and the shared token grant nothing in this mode.
func multiUserUnauthenticated(w http.ResponseWriter) {
	writeAPIError(w, http.StatusUnauthorized, codeUnauthorized,
		"sign in first: sign in with your account, or send a personal access token as a bearer token")
}
