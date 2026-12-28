package services_test

import (
	"context"
	"errors"
	"slices"
	"strings"
	"sync"
	"testing"
	"time"

	"runfoundry/internal/adapters/repository/memory"
	"runfoundry/internal/domain/entity"
	"runfoundry/internal/domain/ports"
	"runfoundry/internal/domain/services"
)

// plainHasher keeps tests fast; production uses Argon2id.
type plainHasher struct{}

func (plainHasher) Hash(p string) (string, error) { return "plain:" + p, nil }
func (plainHasher) Verify(h, p string) (bool, error) {
	if !strings.HasPrefix(h, "plain:") {
		return false, errors.New("malformed")
	}
	return h == "plain:"+p, nil
}

type clock struct {
	mu  sync.Mutex
	now time.Time
}

func (c *clock) Now() time.Time {
	c.mu.Lock()
	defer c.mu.Unlock()
	return c.now
}

func (c *clock) Add(d time.Duration) {
	c.mu.Lock()
	c.now = c.now.Add(d)
	c.mu.Unlock()
}

const adminPassword = "administrator passphrase 1"

type identityFixture struct {
	t     *testing.T
	repo  *memory.Identity
	svc   *services.IdentityService
	clock *clock
	admin entity.Principal
}

func newIdentityFixture(t *testing.T) *identityFixture {
	t.Helper()
	f := &identityFixture{t: t, repo: memory.NewIdentity(), clock: &clock{now: time.Date(2026, 12, 28, 10, 0, 0, 0, time.UTC)}}
	svc, err := services.NewIdentityService(f.repo, services.IdentityOptions{Hasher: plainHasher{}, Now: f.clock.Now})
	if err != nil {
		t.Fatal(err)
	}
	f.svc = svc
	if _, err := svc.BootstrapAdmin(context.Background(), ports.NewUser{Username: "Root", DisplayName: "Root Admin"}, adminPassword); err != nil {
		t.Fatal(err)
	}
	f.admin, _ = f.login("root", adminPassword)
	return f
}

func (f *identityFixture) login(username, password string) (entity.Principal, string) {
	f.t.Helper()
	p, secret, err := f.svc.Login(context.Background(), ports.LoginRequest{Username: username, Password: password, Source: "127.0.0.1"})
	if err != nil {
		f.t.Fatalf("login %s: %v", username, err)
	}
	return p, secret
}

// provision creates and activates a user, returning its principal and
// session secret.
func (f *identityFixture) provision(username string, role entity.UserRole) (entity.Principal, string) {
	f.t.Helper()
	ctx := context.Background()
	_, setup, err := f.svc.CreateUser(ctx, f.admin, ports.NewUser{Username: username, DisplayName: strings.ToUpper(username), Role: role})
	if err != nil {
		f.t.Fatal(err)
	}
	if err := f.svc.CompleteSetup(ctx, setup.Secret, username+" password long enough"); err != nil {
		f.t.Fatal(err)
	}
	return f.login(username, username+" password long enough")
}

func TestBootstrapIsRefusedOnceAnAdminExists(t *testing.T) {
	f := newIdentityFixture(t)
	_, err := f.svc.BootstrapAdmin(context.Background(), ports.NewUser{Username: "second"}, adminPassword)
	if !errors.Is(err, entity.ErrBootstrapRefused) {
		t.Fatalf("second bootstrap: %v", err)
	}
	if !slices.ContainsFunc(f.repo.Audit(), func(e entity.SecurityAuditEvent) bool { return e.Action == "user.bootstrap_admin" }) {
		t.Fatal("bootstrap was not audited")
	}
	if _, err := services.NewIdentityService(memory.NewIdentity(), services.IdentityOptions{}); err == nil {
		t.Fatal("a hasher is required")
	}
}

func TestProvisionSetupAndLogin(t *testing.T) {
	f := newIdentityFixture(t)
	ctx := context.Background()
	user, setup, err := f.svc.CreateUser(ctx, f.admin, ports.NewUser{Username: "Alex", DisplayName: "Alex Nguyen", Email: "alex@example.com", Role: entity.RoleOperator})
	if err != nil {
		t.Fatal(err)
	}
	if user.Status != entity.UserPending || user.Username != "alex" || !strings.HasPrefix(setup.Secret, "rfu_") ||
		!setup.ExpiresAt.Equal(f.clock.Now().Add(30*time.Minute)) {
		t.Fatalf("user = %+v, setup = %+v", user, setup)
	}
	for _, e := range f.repo.Audit() {
		for _, v := range e.Details {
			if strings.Contains(v, setup.Secret) {
				t.Fatal("setup secret leaked into the audit")
			}
		}
	}
	// A pending account cannot sign in, and the error is the generic one.
	if _, _, err := f.svc.Login(ctx, ports.LoginRequest{Username: "alex", Password: "anything at all here"}); !errors.Is(err, entity.ErrInvalidCredentials) {
		t.Fatalf("pending login: %v", err)
	}
	if err := f.svc.CompleteSetup(ctx, setup.Secret, "short"); !errors.Is(err, entity.ErrInvalid) {
		t.Fatalf("short password: %v", err)
	}
	if err := f.svc.CompleteSetup(ctx, setup.Secret, "a long enough passphrase"); err != nil {
		t.Fatal(err)
	}
	// Single use.
	if err := f.svc.CompleteSetup(ctx, setup.Secret, "another long passphrase"); !errors.Is(err, entity.ErrSetupTokenInvalid) {
		t.Fatalf("reused setup: %v", err)
	}
	p, secret, err := f.svc.Login(ctx, ports.LoginRequest{Username: "ALEX", Password: "a long enough passphrase"})
	if err != nil {
		t.Fatal(err)
	}
	if p.ID != "user:"+user.ID || p.Kind != entity.PrincipalUser || p.Role != entity.RoleOperator || !p.Can(entity.PermSupervisionStop) ||
		p.Can(entity.PermPolicyWrite) || p.CSRFToken == "" || !strings.HasPrefix(secret, "rfs_") {
		t.Fatalf("principal = %+v", p)
	}
	again, err := f.svc.Authenticate(ctx, secret)
	if err != nil || again.ID != p.ID || again.CSRFToken != p.CSRFToken {
		t.Fatalf("authenticate: %+v %v", again, err)
	}
}

func TestSetupTokenExpires(t *testing.T) {
	f := newIdentityFixture(t)
	_, setup, err := f.svc.CreateUser(context.Background(), f.admin, ports.NewUser{Username: "late", DisplayName: "Late", Role: entity.RoleViewer})
	if err != nil {
		t.Fatal(err)
	}
	f.clock.Add(31 * time.Minute)
	if err := f.svc.CompleteSetup(context.Background(), setup.Secret, "a long enough passphrase"); !errors.Is(err, entity.ErrSetupTokenInvalid) {
		t.Fatalf("expired setup: %v", err)
	}
}

func TestLoginDoesNotRevealAccountsAndLocksOut(t *testing.T) {
	f := newIdentityFixture(t)
	ctx := context.Background()
	_, _, wrong := f.svc.Login(ctx, ports.LoginRequest{Username: "root", Password: "wrong", Source: "a"})
	if !errors.Is(wrong, entity.ErrInvalidCredentials) {
		t.Fatalf("wrong password: %v", wrong)
	}
	if _, _, err := f.svc.Login(ctx, ports.LoginRequest{Username: "nobody", Password: "x", Source: "a"}); !errors.Is(err, entity.ErrInvalidCredentials) {
		t.Fatalf("unknown user: %v", err)
	}
	// Four more failures reach the lock threshold of five.
	for range 4 {
		f.svc.Login(ctx, ports.LoginRequest{Username: "root", Password: "wrong", Source: "b"})
	}
	_, _, err := f.svc.Login(ctx, ports.LoginRequest{Username: "root", Password: adminPassword, Source: "c"})
	var limited *entity.RateLimitError
	if !errors.As(err, &limited) || limited.RetryAfter <= 0 {
		t.Fatalf("locked account: %v", err)
	}
	f.clock.Add(5*time.Minute + time.Second)
	if _, _, err := f.svc.Login(ctx, ports.LoginRequest{Username: "root", Password: adminPassword, Source: "c"}); err != nil {
		t.Fatalf("after the lock: %v", err)
	}
}

func TestSourceThrottling(t *testing.T) {
	f := newIdentityFixture(t)
	ctx := context.Background()
	for i := range 20 {
		f.svc.Login(ctx, ports.LoginRequest{Username: "guess" + string(rune('a'+i)), Password: "x", Source: "10.0.0.9"})
	}
	_, _, err := f.svc.Login(ctx, ports.LoginRequest{Username: "root", Password: adminPassword, Source: "10.0.0.9"})
	var limited *entity.RateLimitError
	if !errors.As(err, &limited) {
		t.Fatalf("throttled source: %v", err)
	}
	if _, _, err := f.svc.Login(ctx, ports.LoginRequest{Username: "root", Password: adminPassword, Source: "10.0.0.10"}); err != nil {
		t.Fatalf("other source: %v", err)
	}
}

func TestSessionExpiryAndRevocation(t *testing.T) {
	f := newIdentityFixture(t)
	ctx := context.Background()
	_, secret := f.login("root", adminPassword)
	f.clock.Add(29 * time.Minute)
	if _, err := f.svc.Authenticate(ctx, secret); err != nil {
		t.Fatalf("within idle timeout: %v", err)
	}
	f.clock.Add(31 * time.Minute) // idle: 31 minutes since the last use
	if _, err := f.svc.Authenticate(ctx, secret); !errors.Is(err, entity.ErrSessionExpired) {
		t.Fatalf("idle session: %v", err)
	}
	// Absolute lifetime, even when used continuously.
	p, secret := f.login("root", adminPassword)
	for range 12 * 4 {
		f.clock.Add(15 * time.Minute)
		if _, err := f.svc.Authenticate(ctx, secret); err != nil {
			break
		}
	}
	if _, err := f.svc.Authenticate(ctx, secret); !errors.Is(err, entity.ErrSessionExpired) {
		t.Fatalf("session past 12 hours: %v", err)
	}
	// Logout revokes.
	p, secret = f.login("root", adminPassword)
	if err := f.svc.Logout(ctx, p); err != nil {
		t.Fatal(err)
	}
	if _, err := f.svc.Authenticate(ctx, secret); !errors.Is(err, entity.ErrSessionExpired) {
		t.Fatalf("after logout: %v", err)
	}
	if _, err := f.svc.Authenticate(ctx, "rfs_forged"); !errors.Is(err, entity.ErrSessionExpired) {
		t.Fatalf("forged: %v", err)
	}
}

func TestRevalidateDoesNotExtendTheSession(t *testing.T) {
	f := newIdentityFixture(t)
	_, secret := f.login("root", adminPassword)
	for range 4 {
		f.clock.Add(10 * time.Minute)
		f.svc.Revalidate(context.Background(), secret)
	}
	if _, err := f.svc.Revalidate(context.Background(), secret); !errors.Is(err, entity.ErrSessionExpired) {
		t.Fatalf("an open stream kept the idle session alive: %v", err)
	}
}

func TestDisableRevokesSessionsAndTokens(t *testing.T) {
	f := newIdentityFixture(t)
	ctx := context.Background()
	operator, secret := f.provision("op", entity.RoleOperator)
	_, tokenSecret, err := f.svc.CreateToken(ctx, operator, ports.NewToken{Name: "ci", Scopes: []entity.Permission{entity.PermRunsRead}})
	if err != nil {
		t.Fatal(err)
	}
	user, _ := f.svc.User(ctx, f.admin, operator.UserID)
	disabled := entity.UserDisabled
	if _, err := f.svc.UpdateUser(ctx, f.admin, user.ID, ports.UserChange{ExpectedRevision: user.Revision, Status: &disabled, Reason: "left"}); err != nil {
		t.Fatal(err)
	}
	if _, err := f.svc.Authenticate(ctx, secret); !errors.Is(err, entity.ErrSessionExpired) {
		t.Fatalf("session of a disabled user: %v", err)
	}
	if _, err := f.svc.AuthenticateToken(ctx, tokenSecret); !errors.Is(err, entity.ErrUnauthenticated) {
		t.Fatalf("token of a disabled user: %v", err)
	}
	if _, _, err := f.svc.Login(ctx, ports.LoginRequest{Username: "op", Password: "op password long enough"}); !errors.Is(err, entity.ErrInvalidCredentials) {
		t.Fatalf("disabled login: %v", err)
	}
	if err := f.svc.AuthorizeInitiator(ctx, operator.ID, entity.PermSupervisionRetry); !errors.Is(err, entity.ErrPermissionDenied) {
		t.Fatalf("disabled initiator: %v", err)
	}
}

func TestRoleChangeTakesEffectOnTheNextRequest(t *testing.T) {
	f := newIdentityFixture(t)
	ctx := context.Background()
	operator, secret := f.provision("op", entity.RoleOperator)
	user, _ := f.svc.User(ctx, f.admin, operator.UserID)
	viewer := entity.RoleViewer
	if _, err := f.svc.UpdateUser(ctx, f.admin, user.ID, ports.UserChange{ExpectedRevision: user.Revision, Role: &viewer}); err != nil {
		t.Fatal(err)
	}
	p, err := f.svc.Authenticate(ctx, secret)
	if err != nil {
		t.Fatalf("a role change keeps the session: %v", err)
	}
	if p.Can(entity.PermSupervisionStop) || p.Role != entity.RoleViewer {
		t.Fatalf("permissions after demotion: %+v", p)
	}
	// The stale revision is refused.
	if _, err := f.svc.UpdateUser(ctx, f.admin, user.ID, ports.UserChange{ExpectedRevision: user.Revision, Role: &viewer}); !errors.Is(err, entity.ErrStaleRevision) {
		t.Fatalf("stale revision: %v", err)
	}
	if err := f.svc.AuthorizeInitiator(ctx, operator.ID, entity.PermSupervisionRetry); !errors.Is(err, entity.ErrPermissionDenied) {
		t.Fatalf("demoted initiator: %v", err)
	}
}

func TestLastAdministratorIsProtected(t *testing.T) {
	f := newIdentityFixture(t)
	ctx := context.Background()
	root, _ := f.svc.User(ctx, f.admin, f.admin.UserID)
	viewer, disabled := entity.RoleViewer, entity.UserDisabled
	if _, err := f.svc.UpdateUser(ctx, f.admin, root.ID, ports.UserChange{ExpectedRevision: root.Revision, Role: &viewer}); !errors.Is(err, entity.ErrLastAdmin) {
		t.Fatalf("demote last admin: %v", err)
	}
	if _, err := f.svc.UpdateUser(ctx, f.admin, root.ID, ports.UserChange{ExpectedRevision: root.Revision, Status: &disabled}); !errors.Is(err, entity.ErrLastAdmin) {
		t.Fatalf("disable last admin: %v", err)
	}
	if !slices.ContainsFunc(f.repo.Audit(), func(e entity.SecurityAuditEvent) bool { return e.ReasonCode == "last_admin_required" }) {
		t.Fatal("refusal not audited")
	}
	// With a second admin, two concurrent demotions leave one admin.
	second, _ := f.provision("second", entity.RoleAdmin)
	other, _ := f.svc.User(ctx, f.admin, second.UserID)
	root, _ = f.svc.User(ctx, f.admin, f.admin.UserID)
	var wg sync.WaitGroup
	errs := make([]error, 2)
	for i, target := range []entity.Account{root, other} {
		wg.Go(func() {
			_, errs[i] = f.svc.UpdateUser(ctx, f.admin, target.ID, ports.UserChange{ExpectedRevision: target.Revision, Role: &viewer})
		})
	}
	wg.Wait()
	if (errs[0] == nil) == (errs[1] == nil) {
		t.Fatalf("exactly one demotion must succeed: %v", errs)
	}
	admins, _, _ := f.svc.Users(ctx, f.admin, ports.UserFilter{Role: entity.RoleAdmin, Status: entity.UserActive})
	if len(admins) != 1 {
		t.Fatalf("%d active admins", len(admins))
	}
}

func TestAdministrationNeedsPermissionAndIsAudited(t *testing.T) {
	f := newIdentityFixture(t)
	ctx := context.Background()
	supervisor, _ := f.provision("sup", entity.RoleSupervisor)
	if _, _, err := f.svc.CreateUser(ctx, supervisor, ports.NewUser{Username: "x1", DisplayName: "X", Role: entity.RoleAdmin}); !errors.Is(err, entity.ErrPermissionDenied) {
		t.Fatalf("supervisor creating users: %v", err)
	}
	if _, _, err := f.svc.AuditEvents(ctx, supervisor, ports.AuditFilter{}); !errors.Is(err, entity.ErrPermissionDenied) {
		t.Fatalf("supervisor reading the audit: %v", err)
	}
	denied, _, _ := f.svc.AuditEvents(ctx, f.admin, ports.AuditFilter{Outcome: entity.AuditDenied, ActorID: supervisor.ID})
	if len(denied) != 2 {
		t.Fatalf("denials audited = %d", len(denied))
	}
	if _, _, err := f.svc.CreateUser(ctx, f.admin, ports.NewUser{Username: "SUP", DisplayName: "dup", Role: entity.RoleViewer}); !errors.Is(err, entity.ErrUsernameExists) {
		t.Fatalf("duplicate username: %v", err)
	}
	if _, _, err := f.svc.CreateUser(ctx, f.admin, ports.NewUser{Username: "ok", DisplayName: "OK", Role: "owner"}); !errors.Is(err, entity.ErrInvalidRole) {
		t.Fatalf("invalid role: %v", err)
	}
	if _, _, err := f.svc.CreateUser(ctx, f.admin, ports.NewUser{Username: "bad name", DisplayName: "OK", Role: entity.RoleViewer}); !errors.Is(err, entity.ErrInvalid) {
		t.Fatalf("invalid username: %v", err)
	}
}

func TestPasswordResetInvalidatesCredentials(t *testing.T) {
	f := newIdentityFixture(t)
	ctx := context.Background()
	op, secret := f.provision("op", entity.RoleOperator)
	_, token, _ := f.svc.CreateToken(ctx, op, ports.NewToken{Name: "t", Scopes: []entity.Permission{entity.PermRunsRead}})
	reset, err := f.svc.IssuePasswordReset(ctx, f.admin, op.UserID)
	if err != nil {
		t.Fatal(err)
	}
	if err := f.svc.CompleteSetup(ctx, reset.Secret, "a brand new passphrase"); err != nil {
		t.Fatal(err)
	}
	if _, err := f.svc.Authenticate(ctx, secret); err == nil {
		t.Fatal("session survived the reset")
	}
	if _, err := f.svc.AuthenticateToken(ctx, token); err == nil {
		t.Fatal("token survived the reset")
	}
	if _, _, err := f.svc.Login(ctx, ports.LoginRequest{Username: "op", Password: "op password long enough"}); err == nil {
		t.Fatal("old password works")
	}
	f.login("op", "a brand new passphrase")
}

func TestChangePasswordKeepsOnlyTheCurrentSession(t *testing.T) {
	f := newIdentityFixture(t)
	ctx := context.Background()
	p, current := f.provision("op", entity.RoleOperator)
	_, other := f.login("op", "op password long enough")
	if err := f.svc.ChangePassword(ctx, p, "wrong", "a brand new passphrase"); !errors.Is(err, entity.ErrInvalidCredentials) {
		t.Fatalf("wrong current password: %v", err)
	}
	if err := f.svc.ChangePassword(ctx, p, "op password long enough", "a brand new passphrase"); err != nil {
		t.Fatal(err)
	}
	if _, err := f.svc.Authenticate(ctx, current); err != nil {
		t.Fatalf("current session ended: %v", err)
	}
	if _, err := f.svc.Authenticate(ctx, other); err == nil {
		t.Fatal("other session survived")
	}
}

func TestPersonalTokensAreScopedByRole(t *testing.T) {
	f := newIdentityFixture(t)
	ctx := context.Background()
	op, _ := f.provision("op", entity.RoleOperator)
	if _, _, err := f.svc.CreateToken(ctx, op, ports.NewToken{Name: "x", Scopes: []entity.Permission{entity.PermPolicyWrite}}); !errors.Is(err, entity.ErrInvalidTokenScope) {
		t.Fatalf("scope beyond role: %v", err)
	}
	if _, _, err := f.svc.CreateToken(ctx, op, ports.NewToken{Name: "x", Scopes: []entity.Permission{entity.PermRunsRead},
		ExpiresAt: f.clock.Now().Add(91 * 24 * time.Hour)}); !errors.Is(err, entity.ErrInvalid) {
		t.Fatalf("lifetime beyond 90 days: %v", err)
	}
	token, secret, err := f.svc.CreateToken(ctx, op, ports.NewToken{Name: "ci", Scopes: []entity.Permission{entity.PermRunsRead, entity.PermSupervisionStop}})
	if err != nil {
		t.Fatal(err)
	}
	if !strings.HasPrefix(secret, token.Prefix) || len(token.Prefix) >= len(secret) {
		t.Fatalf("prefix %q", token.Prefix)
	}
	p, err := f.svc.AuthenticateToken(ctx, secret)
	if err != nil || p.Kind != entity.PrincipalPersonalToken || !slices.Equal(p.Permissions, []entity.Permission{entity.PermRunsRead, entity.PermSupervisionStop}) {
		t.Fatalf("token principal = %+v, %v", p, err)
	}
	// A token cannot create tokens.
	if _, _, err := f.svc.CreateToken(ctx, p, ports.NewToken{Name: "y", Scopes: []entity.Permission{entity.PermRunsRead}}); !errors.Is(err, entity.ErrPermissionDenied) {
		t.Fatalf("token minting tokens: %v", err)
	}
	// A downgraded owner narrows the token at once.
	user, _ := f.svc.User(ctx, f.admin, op.UserID)
	viewer := entity.RoleViewer
	f.svc.UpdateUser(ctx, f.admin, user.ID, ports.UserChange{ExpectedRevision: user.Revision, Role: &viewer})
	p, _ = f.svc.AuthenticateToken(ctx, secret)
	if p.Can(entity.PermSupervisionStop) || !p.Can(entity.PermRunsRead) {
		t.Fatalf("token after downgrade: %v", p.Permissions)
	}
	if err := f.svc.RevokeToken(ctx, op, token.ID); err != nil {
		t.Fatal(err)
	}
	if _, err := f.svc.AuthenticateToken(ctx, secret); err == nil {
		t.Fatal("revoked token works")
	}
	f.clock.Add(time.Hour)
	_, expiring, _ := f.svc.CreateToken(ctx, op, ports.NewToken{Name: "short", Scopes: []entity.Permission{entity.PermRunsRead}, ExpiresAt: f.clock.Now().Add(time.Hour)})
	f.clock.Add(2 * time.Hour)
	if _, err := f.svc.AuthenticateToken(ctx, expiring); err == nil {
		t.Fatal("expired token works")
	}
}

func TestStorageFailuresFailClosed(t *testing.T) {
	f := newIdentityFixture(t)
	_, secret := f.login("root", adminPassword)
	f.repo.Fail = errors.New("connection refused")
	if _, err := f.svc.Authenticate(context.Background(), secret); !errors.Is(err, entity.ErrAuthUnavailable) {
		t.Fatalf("authenticate: %v", err)
	}
	if err := f.svc.AuthorizeInitiator(context.Background(), f.admin.ID, entity.PermSupervisionRetry); !errors.Is(err, entity.ErrAuthUnavailable) ||
		errors.Is(err, entity.ErrActionForbidden) {
		t.Fatalf("initiator check must wait, not deny: %v", err)
	}
}

func TestAuthorizeInitiatorInEachMode(t *testing.T) {
	f := newIdentityFixture(t)
	ctx := context.Background()
	for _, initiator := range []string{"local", "token:abc", "", "supervisor"} {
		if err := f.svc.AuthorizeInitiator(ctx, initiator, entity.PermSupervisionRetry); !errors.Is(err, entity.ErrPermissionDenied) {
			t.Errorf("legacy initiator %q in multi-user mode: %v", initiator, err)
		}
	}
	if err := f.svc.AuthorizeInitiator(ctx, f.admin.ID, entity.PermSupervisionRetry); err != nil {
		t.Fatal(err)
	}
	legacy, _ := services.NewIdentityService(memory.NewIdentity(), services.IdentityOptions{Mode: entity.AuthModeLocal, Hasher: plainHasher{}})
	if err := legacy.AuthorizeInitiator(ctx, "local", entity.PermSupervisionRetry); err != nil {
		t.Fatalf("legacy mode: %v", err)
	}
}

func TestRecoverAdmin(t *testing.T) {
	f := newIdentityFixture(t)
	ctx := context.Background()
	op, secret := f.provision("op", entity.RoleOperator)
	user, reset, err := f.svc.RecoverAdmin(ctx, "OP")
	if err != nil || user.Role != entity.RoleAdmin || user.Status != entity.UserActive {
		t.Fatalf("recover: %+v %v", user, err)
	}
	if _, err := f.svc.Authenticate(ctx, secret); err == nil {
		t.Fatal("sessions survived recovery")
	}
	if err := f.svc.CompleteSetup(ctx, reset.Secret, "recovered passphrase!"); err != nil {
		t.Fatal(err)
	}
	p, _ := f.login("op", "recovered passphrase!")
	if p.ID != op.ID || !p.Can(entity.PermUsersManage) {
		t.Fatalf("recovered principal = %+v", p)
	}
	if _, _, err := f.svc.RecoverAdmin(ctx, "ghost"); !errors.Is(err, entity.ErrUserNotFound) {
		t.Fatalf("unknown user: %v", err)
	}
}
