package handler

import (
	"encoding/json"
	"errors"
	"net/http"
	"strconv"
	"strings"
	"time"

	"runfoundry/internal/domain/entity"
	"runfoundry/internal/domain/ports"
)

// Identity endpoints (docs/openapi.yaml, "Identity"): sign-in, the
// caller's account, user administration and the security audit.

type principalJSON struct {
	ID               string     `json:"id"`
	Kind             string     `json:"kind"`
	DisplayName      string     `json:"displayName"`
	Role             *string    `json:"role"`
	Permissions      []string   `json:"permissions"`
	AuthMode         string     `json:"authMode"`
	SessionExpiresAt *time.Time `json:"sessionExpiresAt"`
}

type principalResponse struct {
	Principal principalJSON `json:"principal"`
	CSRFToken *string       `json:"csrfToken"`
}

func (h *handler) authMode() entity.AuthMode {
	if h.identity != nil {
		return h.identity.Mode()
	}
	return h.mode
}

func (h *handler) toPrincipalJSON(p entity.Principal) principalJSON {
	result := principalJSON{ID: p.ID, Kind: string(p.Kind), DisplayName: p.DisplayName, Permissions: make([]string, 0, len(p.Permissions)),
		AuthMode: string(h.authMode())}
	for _, permission := range p.Permissions {
		result.Permissions = append(result.Permissions, string(permission))
	}
	if p.Role != "" {
		role := string(p.Role)
		result.Role = &role
	}
	if !p.SessionExpiresAt.IsZero() {
		expires := p.SessionExpiresAt.UTC()
		result.SessionExpiresAt = &expires
	}
	return result
}

func (h *handler) principalResponse(p entity.Principal) principalResponse {
	return principalResponse{Principal: h.toPrincipalJSON(p), CSRFToken: optional(p.CSRFToken)}
}

func (h *handler) getAuthMode(w http.ResponseWriter, _ *http.Request) {
	response := map[string]any{"mode": h.authMode()}
	if h.identity != nil {
		response["minPasswordLength"] = h.identity.MinPasswordLength()
		response["maxTokenLifetimeDays"] = int(h.identity.TokenMaxLifetime().Hours() / 24)
	}
	writeJSON(w, http.StatusOK, response)
}

func (h *handler) getMe(w http.ResponseWriter, r *http.Request) {
	caller, ok := callerOf(r)
	if !ok {
		apiError(w, entity.ErrUnauthenticated)
		return
	}
	writeJSON(w, http.StatusOK, h.principalResponse(caller))
}

type loginRequest struct {
	Username string `json:"username"`
	Password string `json:"password"`
}

func clientSummary(r *http.Request) string {
	agent := r.UserAgent()
	if len(agent) > 200 {
		agent = agent[:200]
	}
	return agent
}

func clientSource(r *http.Request) string {
	host := r.RemoteAddr
	if i := strings.LastIndex(host, ":"); i > 0 {
		host = host[:i]
	}
	return host
}

func (h *handler) login(w http.ResponseWriter, r *http.Request) {
	var request loginRequest
	if !decodeAPIJSON(w, r, &request, false) {
		return
	}
	principal, secret, err := h.identity.Login(r.Context(), ports.LoginRequest{Username: request.Username, Password: request.Password,
		Source: clientSource(r), Client: clientSummary(r)})
	if err != nil {
		apiError(w, err)
		return
	}
	// A new session secret replaces any earlier one (no fixation).
	// The server enforces idle and absolute expiry; the cookie only has to
	// outlive the longest session.
	setSessionCookie(w, r, secret, int((12 * time.Hour).Seconds()))
	writeJSON(w, http.StatusOK, h.principalResponse(principal))
}

func (h *handler) logout(w http.ResponseWriter, r *http.Request) {
	caller, _ := callerOf(r)
	if err := h.identity.Logout(r.Context(), caller); err != nil {
		apiError(w, err)
		return
	}
	clearSessionCookie(w, r)
	w.WriteHeader(http.StatusNoContent)
}

type setupRequest struct {
	Secret   string `json:"secret"`
	Password string `json:"password"`
}

func (h *handler) completeSetup(w http.ResponseWriter, r *http.Request) {
	var request setupRequest
	if !decodeAPIJSON(w, r, &request, false) {
		return
	}
	if err := h.identity.CompleteSetup(r.Context(), strings.TrimSpace(request.Secret), request.Password); err != nil {
		apiError(w, err)
		return
	}
	w.WriteHeader(http.StatusNoContent)
}

type passwordRequest struct {
	CurrentPassword string `json:"currentPassword"`
	NewPassword     string `json:"newPassword"`
}

func (h *handler) changePassword(w http.ResponseWriter, r *http.Request) {
	var request passwordRequest
	if !decodeAPIJSON(w, r, &request, false) {
		return
	}
	caller, _ := callerOf(r)
	if err := h.identity.ChangePassword(r.Context(), caller, request.CurrentPassword, request.NewPassword); err != nil {
		apiError(w, err)
		return
	}
	w.WriteHeader(http.StatusNoContent)
}

type sessionJSON struct {
	ID            string    `json:"id"`
	ClientSummary string    `json:"clientSummary"`
	CreatedAt     time.Time `json:"createdAt"`
	LastSeenAt    time.Time `json:"lastSeenAt"`
	ExpiresAt     time.Time `json:"expiresAt"`
	Current       bool      `json:"current"`
}

func (h *handler) listSessions(w http.ResponseWriter, r *http.Request) {
	caller, _ := callerOf(r)
	sessions, err := h.identity.Sessions(r.Context(), caller)
	if err != nil {
		apiError(w, err)
		return
	}
	items := make([]sessionJSON, 0, len(sessions))
	for _, s := range sessions {
		items = append(items, sessionJSON{ID: s.ID, ClientSummary: s.ClientSummary, CreatedAt: s.CreatedAt, LastSeenAt: s.LastSeenAt,
			ExpiresAt: s.ExpiresAt, Current: s.ID == caller.SessionID})
	}
	writeJSON(w, http.StatusOK, map[string]any{"items": items})
}

func (h *handler) revokeSession(w http.ResponseWriter, r *http.Request) {
	caller, _ := callerOf(r)
	id := r.PathValue("id")
	if err := h.identity.RevokeOwnSession(r.Context(), caller, id); err != nil {
		apiError(w, err)
		return
	}
	if id == caller.SessionID {
		clearSessionCookie(w, r)
	}
	w.WriteHeader(http.StatusNoContent)
}

type tokenJSON struct {
	ID         string     `json:"id"`
	Name       string     `json:"name"`
	Prefix     string     `json:"prefix"`
	Scopes     []string   `json:"scopes"`
	CreatedAt  time.Time  `json:"createdAt"`
	ExpiresAt  time.Time  `json:"expiresAt"`
	LastUsedAt *time.Time `json:"lastUsedAt"`
}

func toTokenJSON(t entity.PersonalAccessToken) tokenJSON {
	result := tokenJSON{ID: t.ID, Name: t.Name, Prefix: t.Prefix, Scopes: make([]string, 0, len(t.Scopes)), CreatedAt: t.CreatedAt,
		ExpiresAt: t.ExpiresAt, LastUsedAt: optionalTime(t.LastUsedAt)}
	for _, scope := range t.Scopes {
		result.Scopes = append(result.Scopes, string(scope))
	}
	return result
}

func optionalTime(t time.Time) *time.Time {
	if t.IsZero() {
		return nil
	}
	utc := t.UTC()
	return &utc
}

type createTokenRequest struct {
	Name          string     `json:"name"`
	Scopes        []string   `json:"scopes"`
	ExpiresAt     *time.Time `json:"expiresAt"`
	ExpiresInDays *int       `json:"expiresInDays"`
}

func (h *handler) listTokens(w http.ResponseWriter, r *http.Request) {
	caller, _ := callerOf(r)
	tokens, err := h.identity.Tokens(r.Context(), caller)
	if err != nil {
		apiError(w, err)
		return
	}
	items := make([]tokenJSON, 0, len(tokens))
	for _, t := range tokens {
		items = append(items, toTokenJSON(t))
	}
	writeJSON(w, http.StatusOK, map[string]any{"items": items})
}

func (h *handler) createToken(w http.ResponseWriter, r *http.Request) {
	var request createTokenRequest
	if !decodeAPIJSON(w, r, &request, false) {
		return
	}
	if request.ExpiresAt != nil && request.ExpiresInDays != nil {
		writeAPIError(w, http.StatusBadRequest, codeInvalidRequest, "send either expiresAt or expiresInDays, not both")
		return
	}
	token := ports.NewToken{Name: request.Name}
	for _, scope := range request.Scopes {
		token.Scopes = append(token.Scopes, entity.Permission(scope))
	}
	switch {
	case request.ExpiresAt != nil:
		token.ExpiresAt = *request.ExpiresAt
	case request.ExpiresInDays != nil:
		if *request.ExpiresInDays < 1 {
			writeAPIError(w, http.StatusBadRequest, codeInvalidRequest, "expiresInDays must be at least 1")
			return
		}
		token.ExpiresAt = time.Now().Add(time.Duration(*request.ExpiresInDays) * 24 * time.Hour)
	}
	caller, _ := callerOf(r)
	created, secret, err := h.identity.CreateToken(r.Context(), caller, token)
	if err != nil {
		apiError(w, err)
		return
	}
	writeJSON(w, http.StatusCreated, map[string]any{"token": toTokenJSON(created), "secret": secret})
}

func (h *handler) revokeToken(w http.ResponseWriter, r *http.Request) {
	caller, _ := callerOf(r)
	if err := h.identity.RevokeToken(r.Context(), caller, r.PathValue("id")); err != nil {
		apiError(w, err)
		return
	}
	w.WriteHeader(http.StatusNoContent)
}

// ---- Administration ----

type userJSON struct {
	ID          string     `json:"id"`
	Username    string     `json:"username"`
	DisplayName string     `json:"displayName"`
	Email       *string    `json:"email"`
	Role        string     `json:"role"`
	Status      string     `json:"status"`
	Revision    int64      `json:"revision"`
	CreatedAt   time.Time  `json:"createdAt"`
	UpdatedAt   time.Time  `json:"updatedAt"`
	LastLoginAt *time.Time `json:"lastLoginAt"`
	DisabledAt  *time.Time `json:"disabledAt"`
}

func toUserJSON(u entity.Account) userJSON {
	return userJSON{ID: u.ID, Username: u.Username, DisplayName: u.DisplayName, Email: optional(u.Email), Role: string(u.Role),
		Status: string(u.Status), Revision: u.Revision, CreatedAt: u.CreatedAt, UpdatedAt: u.UpdatedAt,
		LastLoginAt: optionalTime(u.LastLoginAt), DisabledAt: optionalTime(u.DisabledAt)}
}

type setupSecretJSON struct {
	Secret    string    `json:"secret"`
	ExpiresAt time.Time `json:"expiresAt"`
}

func (h *handler) listUsers(w http.ResponseWriter, r *http.Request) {
	query := r.URL.Query()
	filter := ports.UserFilter{Query: query.Get("q"), Role: entity.UserRole(query.Get("role")), Status: entity.UserStatus(query.Get("status")),
		Cursor: query.Get("cursor")}
	if value := query.Get("limit"); value != "" {
		n, err := strconv.Atoi(value)
		if err != nil || n < 1 || n > 200 {
			writeAPIError(w, http.StatusBadRequest, codeInvalidRequest, "limit must be between 1 and 200")
			return
		}
		filter.Limit = n
	}
	caller, _ := callerOf(r)
	users, next, err := h.identity.Users(r.Context(), caller, filter)
	if err != nil {
		apiError(w, err)
		return
	}
	items := make([]userJSON, 0, len(users))
	for _, u := range users {
		items = append(items, toUserJSON(u))
	}
	writeJSON(w, http.StatusOK, map[string]any{"items": items, "nextCursor": optional(next)})
}

type createUserRequest struct {
	Username    string  `json:"username"`
	DisplayName string  `json:"displayName"`
	Email       *string `json:"email"`
	Role        string  `json:"role"`
}

func (h *handler) createUser(w http.ResponseWriter, r *http.Request) {
	var request createUserRequest
	if !decodeAPIJSON(w, r, &request, false) {
		return
	}
	email := ""
	if request.Email != nil {
		email = *request.Email
	}
	caller, _ := callerOf(r)
	user, setup, err := h.identity.CreateUser(r.Context(), caller, ports.NewUser{Username: request.Username, DisplayName: request.DisplayName,
		Email: email, Role: entity.UserRole(request.Role)})
	if err != nil {
		apiError(w, err)
		return
	}
	writeJSON(w, http.StatusCreated, map[string]any{"user": toUserJSON(user), "setup": setupSecretJSON{Secret: setup.Secret, ExpiresAt: setup.ExpiresAt}})
}

func (h *handler) getUser(w http.ResponseWriter, r *http.Request) {
	caller, _ := callerOf(r)
	user, err := h.identity.User(r.Context(), caller, r.PathValue("id"))
	if err != nil {
		apiError(w, err)
		return
	}
	writeJSON(w, http.StatusOK, toUserJSON(user))
}

type updateUserRequest struct {
	DisplayName      *string         `json:"displayName"`
	Email            json.RawMessage `json:"email"`
	Role             *string         `json:"role"`
	Status           *string         `json:"status"`
	ExpectedRevision *int64          `json:"expectedRevision"`
	Reason           string          `json:"reason"`
}

func (h *handler) updateUser(w http.ResponseWriter, r *http.Request) {
	var request updateUserRequest
	if !decodeAPIJSON(w, r, &request, false) {
		return
	}
	if request.ExpectedRevision == nil {
		writeAPIError(w, http.StatusBadRequest, codeInvalidRequest, "expectedRevision is required")
		return
	}
	change := ports.UserChange{ExpectedRevision: *request.ExpectedRevision, DisplayName: request.DisplayName, Reason: request.Reason}
	if len(request.Email) > 0 {
		email := ""
		if string(request.Email) != "null" {
			if err := json.Unmarshal(request.Email, &email); err != nil {
				writeAPIError(w, http.StatusBadRequest, codeInvalidRequest, "email must be a string or null")
				return
			}
		}
		change.Email = &email
	}
	if request.Role != nil {
		role := entity.UserRole(*request.Role)
		change.Role = &role
	}
	if request.Status != nil {
		status := entity.UserStatus(*request.Status)
		change.Status = &status
	}
	caller, _ := callerOf(r)
	user, err := h.identity.UpdateUser(r.Context(), caller, r.PathValue("id"), change)
	if err != nil {
		apiError(w, err)
		return
	}
	writeJSON(w, http.StatusOK, toUserJSON(user))
}

func (h *handler) issuePasswordReset(w http.ResponseWriter, r *http.Request) {
	caller, _ := callerOf(r)
	setup, err := h.identity.IssuePasswordReset(r.Context(), caller, r.PathValue("id"))
	if err != nil {
		apiError(w, err)
		return
	}
	writeJSON(w, http.StatusCreated, setupSecretJSON{Secret: setup.Secret, ExpiresAt: setup.ExpiresAt})
}

func (h *handler) revokeUserSessions(w http.ResponseWriter, r *http.Request) {
	caller, _ := callerOf(r)
	if err := h.identity.RevokeUserSessions(r.Context(), caller, r.PathValue("id")); err != nil {
		apiError(w, err)
		return
	}
	w.WriteHeader(http.StatusNoContent)
}

var roleText = map[entity.UserRole][2]string{
	entity.RoleViewer:     {"Viewer", "Inspect authorized runs, supervision status, and decision history."},
	entity.RoleOperator:   {"Operator", "Start supervised work and perform permitted operational interventions."},
	entity.RoleSupervisor: {"Supervisor", "Manage supervision policies and authorize eligible recovery actions."},
	entity.RoleAdmin:      {"Admin", "Manage identities, roles, sessions, and platform security settings."},
}

func listRoles(w http.ResponseWriter, _ *http.Request) {
	items := []map[string]any{}
	for _, role := range entity.Roles {
		permissions := []string{}
		for _, p := range role.Permissions() {
			permissions = append(permissions, string(p))
		}
		items = append(items, map[string]any{"id": role, "name": roleText[role][0], "description": roleText[role][1], "permissions": permissions})
	}
	writeJSON(w, http.StatusOK, map[string]any{"items": items})
}

type auditActorJSON struct {
	ID          string  `json:"id"`
	Type        string  `json:"type"`
	DisplayName string  `json:"displayName"`
	Role        *string `json:"role"`
}

func toAuditActorJSON(a entity.AuditActor) auditActorJSON {
	result := auditActorJSON{ID: a.ID, Type: string(a.Type), DisplayName: a.DisplayName}
	if a.Role != "" {
		role := string(a.Role)
		result.Role = &role
	}
	return result
}

type auditEventJSON struct {
	ID           string            `json:"id"`
	Actor        auditActorJSON    `json:"actor"`
	InitiatedBy  *auditActorJSON   `json:"initiatedBy"`
	Action       string            `json:"action"`
	ResourceType string            `json:"resourceType"`
	ResourceID   *string           `json:"resourceId"`
	Outcome      string            `json:"outcome"`
	ReasonCode   *string           `json:"reasonCode"`
	RequestID    *string           `json:"requestId"`
	Details      map[string]string `json:"details"`
	CreatedAt    time.Time         `json:"createdAt"`
}

func (h *handler) listAudit(w http.ResponseWriter, r *http.Request) {
	query := r.URL.Query()
	filter := ports.AuditFilter{ActorID: query.Get("actorId"), Action: query.Get("action"), ResourceType: query.Get("resourceType"),
		ResourceID: query.Get("resourceId"), Outcome: query.Get("outcome"), Cursor: query.Get("cursor")}
	for name, target := range map[string]*time.Time{"from": &filter.Since, "to": &filter.Until} {
		if value := query.Get(name); value != "" {
			t, err := time.Parse(time.RFC3339, value)
			if err != nil {
				writeAPIError(w, http.StatusBadRequest, codeInvalidRequest, name+" must be an RFC 3339 time")
				return
			}
			*target = t
		}
	}
	if value := query.Get("limit"); value != "" {
		n, err := strconv.Atoi(value)
		if err != nil || n < 1 || n > 200 {
			writeAPIError(w, http.StatusBadRequest, codeInvalidRequest, "limit must be between 1 and 200")
			return
		}
		filter.Limit = n
	}
	caller, _ := callerOf(r)
	events, next, err := h.identity.AuditEvents(r.Context(), caller, filter)
	if err != nil {
		apiError(w, err)
		return
	}
	items := make([]auditEventJSON, 0, len(events))
	for _, e := range events {
		item := auditEventJSON{ID: e.ID, Actor: toAuditActorJSON(e.Actor), Action: e.Action, ResourceType: e.ResourceType,
			ResourceID: optional(e.ResourceID), Outcome: e.Outcome, ReasonCode: optional(e.ReasonCode), RequestID: optional(e.RequestID),
			Details: e.Details, CreatedAt: e.CreatedAt}
		if item.Details == nil {
			item.Details = map[string]string{}
		}
		if e.InitiatedBy != nil {
			initiated := toAuditActorJSON(*e.InitiatedBy)
			item.InitiatedBy = &initiated
		}
		items = append(items, item)
	}
	writeJSON(w, http.StatusOK, map[string]any{"items": items, "nextCursor": optional(next)})
}

// rateLimited answers 429 with the delay in Retry-After and the details.
func rateLimited(w http.ResponseWriter, err *entity.RateLimitError) {
	seconds := int(err.RetryAfter.Seconds() + 0.999)
	w.Header().Set("Retry-After", strconv.Itoa(seconds))
	writeJSON(w, http.StatusTooManyRequests, map[string]any{"error": err.Error(), "code": codeAuthRateLimited,
		"details": map[string]int{"retryAfterSeconds": seconds}})
}

func asRateLimit(err error) (*entity.RateLimitError, bool) {
	var limited *entity.RateLimitError
	ok := errors.As(err, &limited)
	return limited, ok
}
