package handler

import (
	"context"
	"encoding/json"
	"errors"
	"net/http"
	"net/http/httptest"
	"slices"
	"strings"
	"testing"
	"time"

	"runfoundry/internal/adapters/repository/memory"
	"runfoundry/internal/domain/entity"
	"runfoundry/internal/domain/ports"
	"runfoundry/internal/domain/services"
)

type plainHasher struct{}

func (plainHasher) Hash(p string) (string, error) { return "plain:" + p, nil }
func (plainHasher) Verify(h, p string) (bool, error) {
	return h == "plain:"+p, nil
}

const rootPassword = "root passphrase is long"

// allOptions serves every optional endpoint; the embedded nil interfaces
// are never called by the route inventory test.
func allOptions() Options {
	return Options{
		Runs: &modelStartRecorder{}, Workflows: modelWorkflow{}, Chats: struct{ ports.ChatService }{}, Library: struct{ ports.Library }{},
		GitHub: struct{ ports.GitHub }{}, Jira: struct{ ports.Jira }{}, Signal: struct{ ports.Signal }{},
		Profiles: struct{ ProfileManager }{}, Models: struct{ ports.ModelCatalog }{}, Preferences: struct{ ports.ModelPreferenceService }{},
		Supervision: struct{ ports.SupervisionService }{}, Executions: struct {
			ports.SupervisedExecutionService
		}{},
		Metrics: http.NotFoundHandler(), LocalSessionKey: testSessionKey,
	}
}

func newTestIdentity(t *testing.T) (*services.IdentityService, *memory.Identity) {
	t.Helper()
	repo := memory.NewIdentity()
	identity, err := services.NewIdentityService(repo, services.IdentityOptions{Hasher: plainHasher{}})
	if err != nil {
		t.Fatal(err)
	}
	if _, err := identity.BootstrapAdmin(context.Background(), ports.NewUser{Username: "root", DisplayName: "Root"}, rootPassword); err != nil {
		t.Fatal(err)
	}
	return identity, repo
}

// Deny by default: every route registered in any mode has an access rule,
// and no rule names a route that does not exist.
func TestEveryRouteHasAnAccessRule(t *testing.T) {
	identity, _ := newTestIdentity(t)
	options := allOptions()
	options.Identity = identity
	multi, _ := newHandler("127.0.0.1:7340", options)
	legacy, _ := newHandler("127.0.0.1:7340", allOptions())
	registered := map[string]bool{}
	for _, pattern := range append(slices.Clone(multi.routes), legacy.routes...) {
		registered[pattern] = true
	}
	for _, pattern := range multi.routes {
		if _, ok := routeRules[pattern]; !ok {
			t.Errorf("route %q has no access rule", pattern)
		}
	}
	for pattern := range routeRules {
		if !registered[pattern] {
			t.Errorf("access rule for unknown route %q", pattern)
		}
	}
	for pattern, rule := range routeRules {
		if rule != rulePublic && rule != ruleAuthenticated && !entity.ValidPermission(entity.Permission(rule)) {
			t.Errorf("route %q needs unknown permission %q", pattern, rule)
		}
	}
	if slices.Contains(multi.routes, "GET /auth/local") {
		t.Error("multi-user mode must not offer the local session sign-in")
	}
}

// identityClient drives a multi-user handler like a browser.
type identityClient struct {
	t      *testing.T
	h      http.Handler
	cookie *http.Cookie
	csrf   string
	bearer string
}

func (c *identityClient) do(method, path, body string) (*httptest.ResponseRecorder, map[string]any) {
	c.t.Helper()
	request := httptest.NewRequest(method, "http://127.0.0.1:7340"+path, strings.NewReader(body))
	request.RemoteAddr = "127.0.0.1:50000"
	if body != "" {
		request.Header.Set("Content-Type", "application/json")
	}
	if c.cookie != nil {
		request.AddCookie(c.cookie)
	}
	if c.csrf != "" {
		request.Header.Set("X-CSRF-Token", c.csrf)
	}
	if c.bearer != "" {
		request.Header.Set("Authorization", "Bearer "+c.bearer)
	}
	recorder := httptest.NewRecorder()
	c.h.ServeHTTP(recorder, request)
	var decoded map[string]any
	_ = json.Unmarshal(recorder.Body.Bytes(), &decoded)
	return recorder, decoded
}

func (c *identityClient) login(username, password string) {
	c.t.Helper()
	recorder, body := c.do(http.MethodPost, "/api/auth/login", `{"username":"`+username+`","password":"`+password+`"}`)
	if recorder.Code != http.StatusOK {
		c.t.Fatalf("login %s: %d %s", username, recorder.Code, recorder.Body)
	}
	for _, cookie := range recorder.Result().Cookies() {
		if cookie.Name == SessionCookieName {
			c.cookie = cookie
		}
	}
	c.csrf, _ = body["csrfToken"].(string)
	if c.cookie == nil || c.csrf == "" {
		c.t.Fatal("login set no session cookie or CSRF token")
	}
}

type multiUserFixture struct {
	t        *testing.T
	h        http.Handler
	identity *services.IdentityService
	repo     *memory.Identity
	fake     *fakeExecutions
	root     *identityClient
}

func newMultiUserFixture(t *testing.T) *multiUserFixture {
	t.Helper()
	identity, repo := newTestIdentity(t)
	fake := &fakeExecutions{}
	store := &chatStore{chats: make(map[string]entity.Chat)}
	fake.chats = store
	chats, err := services.NewChatService(services.NewRunner(map[string]ports.Provider{"claude": echoProvider{}}), store)
	if err != nil {
		t.Fatal(err)
	}
	t.Cleanup(func() { chats.Close() })
	runs := &modelStartRecorder{run: entity.Run{ID: "run_123", State: entity.Running, Definition: entity.Definition{ID: "feature-implementation"}}}
	h := New("127.0.0.1:7340", Options{Runs: runs, Workflows: modelWorkflow{}, Chats: chats, Executions: fake, Identity: identity,
		AuthToken: "legacy-shared-token", LocalSessionKey: testSessionKey})
	f := &multiUserFixture{t: t, h: h, identity: identity, repo: repo, fake: fake}
	f.root = f.client()
	f.root.login("root", rootPassword)
	return f
}

func (f *multiUserFixture) client() *identityClient { return &identityClient{t: f.t, h: f.h} }

// user provisions an account through the API and signs it in.
func (f *multiUserFixture) user(username, role string) *identityClient {
	f.t.Helper()
	recorder, body := f.root.do(http.MethodPost, "/api/users", `{"username":"`+username+`","displayName":"`+strings.ToUpper(username)+`","email":null,"role":"`+role+`"}`)
	if recorder.Code != http.StatusCreated {
		f.t.Fatalf("create %s: %d %s", username, recorder.Code, recorder.Body)
	}
	setup := body["setup"].(map[string]any)["secret"].(string)
	anonymous := f.client()
	if recorder, _ := anonymous.do(http.MethodPost, "/api/auth/setup", `{"secret":"`+setup+`","password":"`+username+` passphrase long"}`); recorder.Code != http.StatusNoContent {
		f.t.Fatalf("setup %s: %d %s", username, recorder.Code, recorder.Body)
	}
	client := f.client()
	client.login(username, username+" passphrase long")
	return client
}

func TestMultiUserModeRejectsLegacyCredentials(t *testing.T) {
	f := newMultiUserFixture(t)
	anonymous := f.client()
	if recorder, body := anonymous.do(http.MethodGet, "/api/auth/mode", ""); recorder.Code != http.StatusOK || body["mode"] != "multi_user" ||
		body["minPasswordLength"] != float64(15) {
		t.Fatalf("mode: %d %v", recorder.Code, body)
	}
	if recorder, body := anonymous.do(http.MethodGet, "/api/runs/run_123", ""); recorder.Code != http.StatusUnauthorized || body["code"] != codeUnauthorized ||
		strings.Contains(body["error"].(string), "runfoundry open") {
		// The local sign-in link grants nothing here, so the hint must not suggest it.
		t.Fatalf("anonymous: %d %v", recorder.Code, body)
	}
	shared := &identityClient{t: t, h: f.h, bearer: "legacy-shared-token"}
	if recorder, _ := shared.do(http.MethodGet, "/api/runs/run_123", ""); recorder.Code != http.StatusUnauthorized {
		t.Fatalf("shared token: %d", recorder.Code)
	}
	local := signedIn(f.h)
	if recorder, _ := doJSON(t, local, http.MethodGet, "/api/runs/run_123", ""); recorder.Code != http.StatusUnauthorized {
		t.Fatalf("local session cookie: %d", recorder.Code)
	}
	if recorder, _ := doJSON(t, f.h, http.MethodGet, "/auth/local?code=x", ""); recorder.Code == http.StatusSeeOther {
		t.Fatal("local sign-in is offered")
	}
}

func TestLoginSessionCookieAndLogout(t *testing.T) {
	f := newMultiUserFixture(t)
	cookie := f.root.cookie
	if !cookie.HttpOnly || cookie.SameSite != http.SameSiteStrictMode || !strings.HasPrefix(cookie.Value, "rfs_") {
		t.Fatalf("cookie = %+v", cookie)
	}
	recorder, body := f.root.do(http.MethodGet, "/api/auth/me", "")
	principal, _ := body["principal"].(map[string]any)
	if recorder.Code != http.StatusOK || principal["kind"] != "user" || principal["role"] != "admin" || principal["authMode"] != "multi_user" ||
		body["csrfToken"] != f.root.csrf || principal["sessionExpiresAt"] == nil {
		t.Fatalf("me: %d %v", recorder.Code, body)
	}
	if strings.Contains(recorder.Body.String(), cookie.Value) {
		t.Fatal("the session secret leaked into a response body")
	}
	wrong := f.client()
	if recorder, body := wrong.do(http.MethodPost, "/api/auth/login", `{"username":"root","password":"nope"}`); recorder.Code != http.StatusUnauthorized ||
		body["code"] != codeInvalidCredentials {
		t.Fatalf("wrong password: %d %v", recorder.Code, body)
	}
	if recorder, body := wrong.do(http.MethodPost, "/api/auth/login", `{"username":"ghost","password":"nope"}`); recorder.Code != http.StatusUnauthorized ||
		body["code"] != codeInvalidCredentials {
		t.Fatalf("unknown user: %d %v", recorder.Code, body)
	}
	// Logging out needs the CSRF token, then ends the session.
	noCSRF := &identityClient{t: t, h: f.h, cookie: cookie}
	if recorder, body := noCSRF.do(http.MethodPost, "/api/auth/logout", ""); recorder.Code != http.StatusForbidden || body["code"] != codeCSRFInvalid {
		t.Fatalf("logout without CSRF: %d %v", recorder.Code, body)
	}
	if recorder, _ := f.root.do(http.MethodPost, "/api/auth/logout", ""); recorder.Code != http.StatusNoContent {
		t.Fatalf("logout: %d %s", recorder.Code, recorder.Body)
	}
	if recorder, body := f.root.do(http.MethodGet, "/api/auth/me", ""); recorder.Code != http.StatusUnauthorized || body["code"] != codeSessionExpired {
		t.Fatalf("after logout: %d %v", recorder.Code, body)
	}
}

func TestSignInIsRateLimited(t *testing.T) {
	f := newMultiUserFixture(t)
	attacker := f.client()
	var recorder *httptest.ResponseRecorder
	var body map[string]any
	for range 12 {
		recorder, body = attacker.do(http.MethodPost, "/api/auth/login", `{"username":"root","password":"guess"}`)
	}
	details, _ := body["details"].(map[string]any)
	if recorder.Code != http.StatusTooManyRequests || body["code"] != codeAuthRateLimited || recorder.Header().Get("Retry-After") == "" ||
		details["retryAfterSeconds"] == nil {
		t.Fatalf("throttled: %d %v %v", recorder.Code, body, recorder.Header())
	}
}

func pausedExecution() entity.SupervisedExecution {
	return entity.SupervisedExecution{RunID: "run_123", Status: entity.ExecutionPaused, Revision: 12, CurrentStepID: "merge-pr",
		Intervention: &entity.Intervention{ID: "int_123", Reason: "approval_required", Message: "A required review is missing.",
			AvailableResolutions: []string{entity.ResolutionRecheckApprove, entity.ResolutionStop}, DeadlineAt: time.Now().Add(time.Hour)}}
}

func TestExecutionControlsFollowTheCallersRole(t *testing.T) {
	f := newMultiUserFixture(t)
	f.fake.execution = pausedExecution()
	viewer, operator := f.user("vic", "viewer"), f.user("opal", "operator")
	_, body := viewer.do(http.MethodGet, "/api/runs/run_123/supervision/execution", "")
	if commands := body["allowedCommands"].([]any); len(commands) != 0 {
		t.Fatalf("viewer commands = %v", commands)
	}
	if resolutions := body["intervention"].(map[string]any)["availableResolutions"].([]any); len(resolutions) != 0 {
		t.Fatalf("viewer resolutions = %v", resolutions)
	}
	_, body = operator.do(http.MethodGet, "/api/runs/run_123/supervision/execution", "")
	if commands := body["allowedCommands"].([]any); len(commands) != 4 {
		t.Fatalf("operator commands = %v", commands)
	}
	// A viewer's legacy run control is refused at the route and audited.
	if recorder, body := viewer.do(http.MethodPost, "/api/runs/run_123/cancel", ""); recorder.Code != http.StatusForbidden || body["code"] != codeActionForbidden {
		t.Fatalf("viewer cancel: %d %v", recorder.Code, body)
	}
	if len(f.fake.guarded) != 0 {
		t.Fatal("the refused control reached the service")
	}
	if !slices.ContainsFunc(f.repo.Audit(), func(e entity.SecurityAuditEvent) bool {
		return e.Outcome == entity.AuditDenied && e.Action == string(entity.PermSupervisionStop) && e.Actor.DisplayName == "VIC"
	}) {
		t.Fatal("denial not audited")
	}
	// The operator's command needs the CSRF token.
	command := `{"command":"resume","expectedRevision":12,"requestId":"r1"}`
	noCSRF := &identityClient{t: t, h: f.h, cookie: operator.cookie}
	if recorder, _ := noCSRF.do(http.MethodPost, "/api/runs/run_123/supervision/commands", command); recorder.Code != http.StatusForbidden {
		t.Fatalf("command without CSRF: %d", recorder.Code)
	}
	recorder, _ := operator.do(http.MethodPost, "/api/runs/run_123/supervision/commands", command)
	if recorder.Code != http.StatusAccepted || !strings.HasPrefix(f.fake.principal, "user:") {
		t.Fatalf("operator command: %d %s (principal %q)", recorder.Code, recorder.Body, f.fake.principal)
	}
	if !slices.ContainsFunc(f.repo.Audit(), func(e entity.SecurityAuditEvent) bool {
		return e.Outcome == entity.AuditAllowed && e.Action == "supervision.resume" && e.ResourceID == "run_123"
	}) {
		t.Fatal("command not audited")
	}
	// A refusal from the service (state-dependent permission) is audited too.
	f.fake.commandErr = entity.ErrPermissionDenied
	if recorder, _ := operator.do(http.MethodPost, "/api/runs/run_123/supervision/commands", `{"command":"retry","expectedRevision":12,"requestId":"r2"}`); recorder.Code != http.StatusForbidden {
		t.Fatalf("refused command: %d", recorder.Code)
	}
}

func TestPolicyChangesNeedSupervisors(t *testing.T) {
	f := newMultiUserFixture(t)
	operator, supervisor := f.user("opal", "operator"), f.user("sam", "supervisor")
	recorder, body := operator.do(http.MethodPost, "/api/chats", `{"provider":"claude","content":"hi","supervision":{"enabled":true}}`)
	if recorder.Code != http.StatusForbidden || body["code"] != codeActionForbidden {
		t.Fatalf("operator supervised chat: %d %v", recorder.Code, body)
	}
	if recorder, _ := operator.do(http.MethodPut, "/api/chats/c1/supervision", `{"expectedRevision":0,"config":{"enabled":true}}`); recorder.Code != http.StatusForbidden {
		t.Fatalf("operator policy save: %d", recorder.Code)
	}
	if recorder, _ := operator.do(http.MethodPost, "/api/runs/run_123/supervise", `{"config":{"enabled":true}}`); recorder.Code != http.StatusForbidden {
		t.Fatalf("operator inline policy: %d", recorder.Code)
	}
	if recorder, _ := operator.do(http.MethodPut, "/api/workflows/w/definition", `{}`); recorder.Code != http.StatusForbidden {
		t.Fatalf("operator workflow edit: %d", recorder.Code)
	}
	if recorder, body := supervisor.do(http.MethodPost, "/api/chats", `{"provider":"claude","content":"hi","supervision":{"enabled":true}}`); recorder.Code != http.StatusCreated {
		t.Fatalf("supervisor supervised chat: %d %v", recorder.Code, body)
	}
	if recorder, _ := supervisor.do(http.MethodGet, "/api/users", ""); recorder.Code != http.StatusForbidden {
		t.Fatalf("supervisor listing users: %d", recorder.Code)
	}
}

func TestUserAdministrationAPI(t *testing.T) {
	f := newMultiUserFixture(t)
	recorder, body := f.root.do(http.MethodPost, "/api/users", `{"username":"alex","displayName":"Alex Nguyen","email":"alex@example.com","role":"operator"}`)
	if recorder.Code != http.StatusCreated {
		t.Fatalf("create: %d %s", recorder.Code, recorder.Body)
	}
	user := body["user"].(map[string]any)
	id := user["id"].(string)
	if user["status"] != "pending" || user["revision"] != float64(1) || user["lastLoginAt"] != nil || body["setup"].(map[string]any)["secret"] == "" {
		t.Fatalf("created = %v", body)
	}
	if recorder, body := f.root.do(http.MethodPost, "/api/users", `{"username":"ALEX","displayName":"Dup","role":"viewer"}`); recorder.Code != http.StatusConflict ||
		body["code"] != codeUsernameExists {
		t.Fatalf("duplicate: %d %v", recorder.Code, body)
	}
	if recorder, body := f.root.do(http.MethodPost, "/api/users", `{"username":"x2","displayName":"X","role":"owner"}`); recorder.Code != http.StatusUnprocessableEntity ||
		body["code"] != codeInvalidRole {
		t.Fatalf("invalid role: %d %v", recorder.Code, body)
	}
	if recorder, body := f.root.do(http.MethodPatch, "/api/users/"+id, `{"role":"supervisor","expectedRevision":1,"reason":"owns policies","email":null}`); recorder.Code != http.StatusOK ||
		body["role"] != "supervisor" || body["email"] != nil || body["revision"] != float64(2) {
		t.Fatalf("patch: %d %v", recorder.Code, body)
	}
	if recorder, body := f.root.do(http.MethodPatch, "/api/users/"+id, `{"role":"viewer","expectedRevision":1}`); recorder.Code != http.StatusConflict ||
		body["code"] != codeStaleRevision {
		t.Fatalf("stale: %d %v", recorder.Code, body)
	}
	_, me := f.root.do(http.MethodGet, "/api/auth/me", "")
	rootID := strings.TrimPrefix(me["principal"].(map[string]any)["id"].(string), "user:")
	_, rootUser := f.root.do(http.MethodGet, "/api/users/"+rootID, "")
	if recorder, body := f.root.do(http.MethodPatch, "/api/users/"+rootID, `{"status":"disabled","expectedRevision":`+jsonNumber(rootUser["revision"])+`}`); recorder.Code != http.StatusConflict ||
		body["code"] != codeLastAdminRequired {
		t.Fatalf("last admin: %d %v", recorder.Code, body)
	}
	if recorder, body := f.root.do(http.MethodGet, "/api/users/not-a-user", ""); recorder.Code != http.StatusNotFound || body["code"] != codeUserNotFound {
		t.Fatalf("unknown user: %d %v", recorder.Code, body)
	}
	if recorder, body := f.root.do(http.MethodGet, "/api/users?role=supervisor", ""); recorder.Code != http.StatusOK || len(body["items"].([]any)) != 1 {
		t.Fatalf("list: %d %v", recorder.Code, body)
	}
	if recorder, body := f.root.do(http.MethodPost, "/api/users/"+id+"/password-reset", ""); recorder.Code != http.StatusCreated || body["secret"] == "" {
		t.Fatalf("reset: %d %v", recorder.Code, body)
	}
	if recorder, _ := f.root.do(http.MethodPost, "/api/users/"+id+"/revoke-sessions", ""); recorder.Code != http.StatusNoContent {
		t.Fatalf("revoke sessions: %d", recorder.Code)
	}
	if recorder, body := f.root.do(http.MethodGet, "/api/roles", ""); recorder.Code != http.StatusOK || len(body["items"].([]any)) != 4 {
		t.Fatalf("roles: %d %v", recorder.Code, body)
	}
	recorder, body = f.root.do(http.MethodGet, "/api/security/audit?outcome=allowed&limit=5", "")
	items, _ := body["items"].([]any)
	if recorder.Code != http.StatusOK || len(items) != 5 {
		t.Fatalf("audit: %d %v", recorder.Code, body)
	}
	if strings.Contains(recorder.Body.String(), "rfu_") || strings.Contains(recorder.Body.String(), "rfs_") {
		t.Fatal("a secret reached the audit")
	}
}

func jsonNumber(v any) string {
	data, _ := json.Marshal(v)
	return string(data)
}

func TestPersonalAccessTokensAPI(t *testing.T) {
	f := newMultiUserFixture(t)
	operator := f.user("opal", "operator")
	if recorder, body := operator.do(http.MethodPost, "/api/auth/tokens", `{"name":"ci","scopes":["users.manage"]}`); recorder.Code != http.StatusUnprocessableEntity ||
		body["code"] != codeInvalidTokenScope {
		t.Fatalf("excess scope: %d %v", recorder.Code, body)
	}
	recorder, body := operator.do(http.MethodPost, "/api/auth/tokens", `{"name":"ci","scopes":["runs.read"],"expiresInDays":7}`)
	if recorder.Code != http.StatusCreated {
		t.Fatalf("create token: %d %s", recorder.Code, recorder.Body)
	}
	secret := body["secret"].(string)
	tokenID := body["token"].(map[string]any)["id"].(string)
	automation := &identityClient{t: t, h: f.h, bearer: secret}
	if recorder, _ := automation.do(http.MethodGet, "/api/runs/run_123", ""); recorder.Code != http.StatusOK {
		t.Fatalf("token read: %d %s", recorder.Code, recorder.Body)
	}
	// Bearer requests need no CSRF token, but the scope still applies.
	if recorder, _ := automation.do(http.MethodPost, "/api/runs/run_123/cancel", ""); recorder.Code != http.StatusForbidden {
		t.Fatalf("token beyond scope: %d", recorder.Code)
	}
	if recorder, body := operator.do(http.MethodGet, "/api/auth/tokens", ""); recorder.Code != http.StatusOK || len(body["items"].([]any)) != 1 ||
		strings.Contains(recorder.Body.String(), secret) {
		t.Fatalf("list tokens: %d %v", recorder.Code, body)
	}
	if recorder, _ := operator.do(http.MethodDelete, "/api/auth/tokens/"+tokenID, ""); recorder.Code != http.StatusNoContent {
		t.Fatalf("revoke token: %d", recorder.Code)
	}
	if recorder, _ := automation.do(http.MethodGet, "/api/runs/run_123", ""); recorder.Code != http.StatusUnauthorized {
		t.Fatalf("revoked token: %d", recorder.Code)
	}
}

func TestOwnSessionsAndPassword(t *testing.T) {
	f := newMultiUserFixture(t)
	operator := f.user("opal", "operator")
	second := f.client()
	second.login("opal", "opal passphrase long")
	recorder, body := operator.do(http.MethodGet, "/api/auth/sessions", "")
	items := body["items"].([]any)
	if recorder.Code != http.StatusOK || len(items) != 2 {
		t.Fatalf("sessions: %d %v", recorder.Code, body)
	}
	var other string
	for _, item := range items {
		if s := item.(map[string]any); s["current"] == false {
			other = s["id"].(string)
		}
	}
	if recorder, _ := operator.do(http.MethodDelete, "/api/auth/sessions/"+other, ""); recorder.Code != http.StatusNoContent {
		t.Fatalf("revoke own session: %d", recorder.Code)
	}
	if recorder, _ := second.do(http.MethodGet, "/api/runs/run_123", ""); recorder.Code != http.StatusUnauthorized {
		t.Fatalf("revoked session: %d", recorder.Code)
	}
	if recorder, body := operator.do(http.MethodPut, "/api/auth/password", `{"currentPassword":"wrong","newPassword":"a new long passphrase"}`); recorder.Code != http.StatusUnauthorized ||
		body["code"] != codeInvalidCredentials {
		t.Fatalf("wrong current password: %d %v", recorder.Code, body)
	}
	if recorder, _ := operator.do(http.MethodPut, "/api/auth/password", `{"currentPassword":"opal passphrase long","newPassword":"a new long passphrase"}`); recorder.Code != http.StatusNoContent {
		t.Fatalf("change password: %d %s", recorder.Code, recorder.Body)
	}
	if recorder, _ := operator.do(http.MethodGet, "/api/runs/run_123", ""); recorder.Code != http.StatusOK {
		t.Fatalf("current session after the change: %d", recorder.Code)
	}
}

func TestStreamGuardEndsRevokedStreams(t *testing.T) {
	f := newMultiUserFixture(t)
	operator := f.user("opal", "operator")
	h, _ := newHandler("127.0.0.1:7340", Options{Runs: &modelStartRecorder{}, Identity: f.identity})
	ctx := context.Background()
	principal, err := f.identity.Authenticate(ctx, operator.cookie.Value)
	if err != nil {
		t.Fatal(err)
	}
	request := httptest.NewRequest(http.MethodGet, "/api/runs/x/events", nil).WithContext(
		context.WithValue(ctx, credentialKey{}, credential{secret: operator.cookie.Value, cookie: true}))
	current := principal
	guard := h.streamGuard(request, &current)
	if events, end := guard(); len(events) != 0 || end {
		t.Fatalf("unchanged: %v %v", events, end)
	}
	// A role change is announced without ending the stream.
	user, _ := f.identity.User(ctx, f.rootPrincipal(), principal.UserID)
	supervisor := entity.RoleSupervisor
	if _, err := f.identity.UpdateUser(ctx, f.rootPrincipal(), user.ID, ports.UserChange{ExpectedRevision: user.Revision, Role: &supervisor}); err != nil {
		t.Fatal(err)
	}
	events, end := guard()
	if len(events) != 1 || events[0].name != "identity.permissions.updated" || end || current.Role != entity.RoleSupervisor {
		t.Fatalf("role change: %v %v %v", events, end, current.Role)
	}
	// Disabling the account ends the stream with its reason.
	user, _ = f.identity.User(ctx, f.rootPrincipal(), principal.UserID)
	disabled := entity.UserDisabled
	if _, err := f.identity.UpdateUser(ctx, f.rootPrincipal(), user.ID, ports.UserChange{ExpectedRevision: user.Revision, Status: &disabled}); err != nil {
		t.Fatal(err)
	}
	events, end = guard()
	if len(events) != 1 || !end || (events[0].name != "identity.account.disabled" && events[0].name != "identity.session.revoked") {
		t.Fatalf("disabled: %v %v", events, end)
	}
	// Storage failures end the stream without a verdict.
	f.repo.Fail = errors.New("down")
	if events, end := guard(); len(events) != 0 || !end {
		t.Fatalf("outage: %v %v", events, end)
	}
}

func (f *multiUserFixture) rootPrincipal() entity.Principal {
	p, err := f.identity.Authenticate(context.Background(), f.root.cookie.Value)
	if err != nil {
		f.t.Fatal(err)
	}
	return p
}

func TestLegacyModesKeepFullAccess(t *testing.T) {
	h, _ := modelHandler(&modelStartRecorder{}, "")
	recorder, body := doJSON(t, h, http.MethodGet, "/api/auth/me", "")
	principal, _ := body["principal"].(map[string]any)
	if recorder.Code != http.StatusOK || principal["kind"] != "local" || principal["authMode"] != "local" ||
		len(principal["permissions"].([]any)) != len(entity.Permissions) {
		t.Fatalf("local me: %d %v", recorder.Code, body)
	}
	if recorder, _ := doJSON(t, h, http.MethodPost, "/api/auth/login", `{}`); recorder.Code != http.StatusNotFound {
		t.Fatalf("login in local mode: %d", recorder.Code)
	}
	tokenHandler, _ := modelHandler(&modelStartRecorder{}, "secret-token")
	request := httptest.NewRequest(http.MethodGet, "http://127.0.0.1:7340/api/auth/mode", nil)
	request.Header.Set("Authorization", "Bearer secret-token")
	mode := httptest.NewRecorder()
	tokenHandler.ServeHTTP(mode, request)
	if !strings.Contains(mode.Body.String(), `"shared_token"`) {
		t.Fatalf("token mode: %s", mode.Body)
	}
}

func TestDecisionHistoryNamesActors(t *testing.T) {
	f := newMultiUserFixture(t)
	f.fake.execution = pausedExecution()
	operator := f.user("opal", "operator")
	_, me := operator.do(http.MethodGet, "/api/auth/me", "")
	operatorID := me["principal"].(map[string]any)["id"].(string)
	now := time.Now()
	f.fake.decisions = []entity.SupervisorDecision{
		{ID: "d3", RunID: "run_123", Action: "retry", Source: "human", Outcome: "succeeded", Actor: operatorID, CreatedAt: now},
		{ID: "d2", RunID: "run_123", Action: "pause", Source: "rule", Outcome: "succeeded", Actor: "supervisor", InitiatedBy: operatorID, CreatedAt: now},
		{ID: "d1", RunID: "run_123", Action: "stop", Source: "human", Outcome: "succeeded", Actor: "token:abc", CreatedAt: now},
		{ID: "d0", RunID: "run_123", Action: "stop", Source: "human", Outcome: "succeeded", Actor: operatorID,
			ActorSnapshot: &entity.AuditActor{ID: operatorID, Type: entity.PrincipalUser, DisplayName: "Opal (then)", Role: entity.RoleOperator}, CreatedAt: now},
	}
	_, body := operator.do(http.MethodGet, "/api/runs/run_123/supervision/decisions", "")
	items := body["items"].([]any)
	actor := func(i int, key string) map[string]any {
		v, _ := items[i].(map[string]any)[key].(map[string]any)
		return v
	}
	if actor(0, "actor")["displayName"] != "OPAL" || actor(0, "actor")["type"] != "user" {
		t.Fatalf("human actor: %v", items[0])
	}
	if actor(1, "actor")["displayName"] != "Supervisor" || actor(1, "initiatedBy")["displayName"] != "OPAL" {
		t.Fatalf("system actor: %v", items[1])
	}
	if actor(2, "actor")["type"] != "shared_token" || actor(2, "actor")["displayName"] != "Shared token" {
		t.Fatalf("legacy actor: %v", items[2])
	}
	if actor(3, "actor")["displayName"] != "Opal (then)" {
		t.Fatalf("snapshot actor: %v", items[3])
	}
}
