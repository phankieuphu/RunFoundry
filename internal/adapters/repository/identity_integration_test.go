package repository_test

import (
	"context"
	"errors"
	"strings"
	"sync"
	"sync/atomic"
	"testing"
	"time"

	"runfoundry/internal/adapters/repository"
	"runfoundry/internal/domain/entity"
	"runfoundry/internal/domain/ports"
	"runfoundry/internal/domain/services"
)

type plainHasher struct{}

func (plainHasher) Hash(p string) (string, error)    { return "plain:" + p, nil }
func (plainHasher) Verify(h, p string) (bool, error) { return h == "plain:"+p, nil }

const rootPassword = "root passphrase is long"

type pgIdentity struct {
	repo  *repository.IdentityRepository
	svc   *services.IdentityService
	admin entity.Principal
	t     *testing.T
}

func newPGIdentity(t *testing.T) *pgIdentity {
	t.Helper()
	store := testStore(t)
	repo := repository.NewIdentityRepository(store.DB)
	svc, err := services.NewIdentityService(repo, services.IdentityOptions{Hasher: plainHasher{}})
	if err != nil {
		t.Fatal(err)
	}
	ctx := context.Background()
	if _, err := svc.BootstrapAdmin(ctx, ports.NewUser{Username: "root", DisplayName: "Root"}, rootPassword); err != nil {
		t.Fatal(err)
	}
	admin, _, err := svc.Login(ctx, ports.LoginRequest{Username: "root", Password: rootPassword, Source: "test"})
	if err != nil {
		t.Fatal(err)
	}
	return &pgIdentity{repo: repo, svc: svc, admin: admin, t: t}
}

func (p *pgIdentity) provision(username string, role entity.UserRole) (entity.Principal, string) {
	p.t.Helper()
	ctx := context.Background()
	_, setup, err := p.svc.CreateUser(ctx, p.admin, ports.NewUser{Username: username, DisplayName: username, Role: role})
	if err != nil {
		p.t.Fatal(err)
	}
	if err := p.svc.CompleteSetup(ctx, setup.Secret, username+" passphrase long"); err != nil {
		p.t.Fatal(err)
	}
	principal, secret, err := p.svc.Login(ctx, ports.LoginRequest{Username: username, Password: username + " passphrase long", Source: "test"})
	if err != nil {
		p.t.Fatal(err)
	}
	return principal, secret
}

func TestIdentityBootstrapAndSessionsInPostgres(t *testing.T) {
	p := newPGIdentity(t)
	ctx := context.Background()
	if _, err := p.svc.BootstrapAdmin(ctx, ports.NewUser{Username: "again"}, rootPassword); !errors.Is(err, entity.ErrBootstrapRefused) {
		t.Fatalf("second bootstrap: %v", err)
	}
	op, secret := p.provision("op", entity.RoleOperator)
	if got, err := p.svc.Authenticate(ctx, secret); err != nil || got.ID != op.ID || got.Role != entity.RoleOperator {
		t.Fatalf("authenticate: %+v %v", got, err)
	}
	sessions, err := p.svc.Sessions(ctx, op)
	if err != nil || len(sessions) != 1 || sessions[0].ID != op.SessionID {
		t.Fatalf("sessions: %v %v", sessions, err)
	}
	if err := p.svc.RevokeOwnSession(ctx, op, op.SessionID); err != nil {
		t.Fatal(err)
	}
	if _, err := p.svc.Authenticate(ctx, secret); !errors.Is(err, entity.ErrSessionExpired) {
		t.Fatalf("revoked session: %v", err)
	}
	user, err := p.svc.User(ctx, p.admin, op.UserID)
	if err != nil || user.LastLoginAt.IsZero() || user.Status != entity.UserActive {
		t.Fatalf("user: %+v %v", user, err)
	}
}

func TestConcurrentUsernameCreationInPostgres(t *testing.T) {
	p := newPGIdentity(t)
	var created, taken atomic.Int32
	var wg sync.WaitGroup
	for range 8 {
		wg.Go(func() {
			_, _, err := p.svc.CreateUser(context.Background(), p.admin, ports.NewUser{Username: "Same", DisplayName: "Same", Role: entity.RoleViewer})
			switch {
			case err == nil:
				created.Add(1)
			case errors.Is(err, entity.ErrUsernameExists):
				taken.Add(1)
			default:
				t.Error(err)
			}
		})
	}
	wg.Wait()
	if created.Load() != 1 || taken.Load() != 7 {
		t.Fatalf("created %d, taken %d", created.Load(), taken.Load())
	}
}

func TestConcurrentSetupConsumptionInPostgres(t *testing.T) {
	p := newPGIdentity(t)
	_, setup, err := p.svc.CreateUser(context.Background(), p.admin, ports.NewUser{Username: "new", DisplayName: "New", Role: entity.RoleViewer})
	if err != nil {
		t.Fatal(err)
	}
	var ok, refused atomic.Int32
	var wg sync.WaitGroup
	for i := range 8 {
		wg.Go(func() {
			err := p.svc.CompleteSetup(context.Background(), setup.Secret, strings.Repeat("x", 15)+string(rune('a'+i)))
			switch {
			case err == nil:
				ok.Add(1)
			case errors.Is(err, entity.ErrSetupTokenInvalid):
				refused.Add(1)
			default:
				t.Error(err)
			}
		})
	}
	wg.Wait()
	if ok.Load() != 1 || refused.Load() != 7 {
		t.Fatalf("ok %d, refused %d", ok.Load(), refused.Load())
	}
}

func TestConcurrentAdminDemotionKeepsAnAdminInPostgres(t *testing.T) {
	p := newPGIdentity(t)
	ctx := context.Background()
	second, _ := p.provision("second", entity.RoleAdmin)
	viewer := entity.RoleViewer
	for round := range 3 {
		root, _ := p.svc.User(ctx, p.admin, p.admin.UserID)
		other, _ := p.svc.User(ctx, p.admin, second.UserID)
		errs := make([]error, 2)
		var wg sync.WaitGroup
		for i, target := range []entity.Account{root, other} {
			wg.Go(func() {
				_, errs[i] = p.svc.UpdateUser(ctx, p.admin, target.ID, ports.UserChange{ExpectedRevision: target.Revision, Role: &viewer})
			})
		}
		wg.Wait()
		admins, _, err := p.svc.Users(ctx, p.admin, ports.UserFilter{Role: entity.RoleAdmin, Status: entity.UserActive})
		if err != nil || len(admins) != 1 {
			t.Fatalf("round %d: %d active admins (%v), errors %v", round, len(admins), err, errs)
		}
		if !errors.Is(errs[0], entity.ErrLastAdmin) && !errors.Is(errs[1], entity.ErrLastAdmin) {
			t.Fatalf("round %d: no demotion was refused: %v", round, errs)
		}
		// Restore both as admins for the next round (from the remaining
		// admin, whichever it is).
		remaining := admins[0]
		actor := p.admin
		if remaining.ID != p.admin.UserID {
			actor = second
		}
		admin := entity.RoleAdmin
		for _, id := range []string{p.admin.UserID, second.UserID} {
			u, _ := p.svc.User(ctx, actor, id)
			if u.Role != entity.RoleAdmin {
				if _, err := p.svc.UpdateUser(ctx, actor, id, ports.UserChange{ExpectedRevision: u.Revision, Role: &admin}); err != nil {
					t.Fatal(err)
				}
			}
		}
		// A role change keeps sessions, so both principals stay usable.
		if refreshed, err := p.svc.User(ctx, actor, p.admin.UserID); err != nil || refreshed.Role != entity.RoleAdmin {
			t.Fatalf("restore: %+v %v", refreshed, err)
		}
	}
}

func TestDisableAndResetRevokeCredentialsInPostgres(t *testing.T) {
	p := newPGIdentity(t)
	ctx := context.Background()
	op, secret := p.provision("op", entity.RoleOperator)
	_, token, err := p.svc.CreateToken(ctx, op, ports.NewToken{Name: "ci", Scopes: []entity.Permission{entity.PermRunsRead}})
	if err != nil {
		t.Fatal(err)
	}
	if got, err := p.svc.AuthenticateToken(ctx, token); err != nil || got.Kind != entity.PrincipalPersonalToken {
		t.Fatalf("token: %+v %v", got, err)
	}
	user, _ := p.svc.User(ctx, p.admin, op.UserID)
	disabled := entity.UserDisabled
	if _, err := p.svc.UpdateUser(ctx, p.admin, user.ID, ports.UserChange{ExpectedRevision: user.Revision, Status: &disabled}); err != nil {
		t.Fatal(err)
	}
	if _, err := p.svc.Authenticate(ctx, secret); err == nil {
		t.Fatal("session of a disabled account")
	}
	if _, err := p.svc.AuthenticateToken(ctx, token); err == nil {
		t.Fatal("token of a disabled account")
	}
	user, _ = p.svc.User(ctx, p.admin, op.UserID)
	if user.DisabledAt.IsZero() {
		t.Fatal("disabledAt not recorded")
	}
	active := entity.UserActive
	if _, err := p.svc.UpdateUser(ctx, p.admin, user.ID, ports.UserChange{ExpectedRevision: user.Revision, Status: &active}); err != nil {
		t.Fatal(err)
	}
	if _, err := p.svc.AuthenticateToken(ctx, token); err == nil {
		t.Fatal("reactivation must not restore revoked tokens")
	}
	reset, err := p.svc.IssuePasswordReset(ctx, p.admin, op.UserID)
	if err != nil {
		t.Fatal(err)
	}
	if err := p.svc.CompleteSetup(ctx, reset.Secret, "brand new passphrase"); err != nil {
		t.Fatal(err)
	}
	if _, _, err := p.svc.Login(ctx, ports.LoginRequest{Username: "op", Password: "op passphrase long", Source: "x"}); err == nil {
		t.Fatal("old password after reset")
	}
	if _, _, err := p.svc.Login(ctx, ports.LoginRequest{Username: "op", Password: "brand new passphrase", Source: "x"}); err != nil {
		t.Fatal(err)
	}
}

func TestSecurityAuditIsAppendOnlyAndAtomicInPostgres(t *testing.T) {
	store := testStore(t)
	repo := repository.NewIdentityRepository(store.DB)
	ctx := context.Background()
	now := time.Now().UTC()
	user := entity.Account{ID: "11111111-1111-4111-8111-111111111111", Username: "x", DisplayName: "X", Status: entity.UserPending,
		Role: entity.RoleViewer, AuthVersion: 1, Revision: 1, CreatedBy: "test", CreatedAt: now, UpdatedAt: now}
	setup := entity.SetupToken{ID: "22222222-2222-4222-8222-222222222222", Purpose: entity.SetupPurposeInitial, Digest: []byte("d"),
		CreatedBy: "test", CreatedAt: now, ExpiresAt: now.Add(time.Hour)}
	// An audit event that cannot be stored rolls the change back.
	if err := repo.CreateUser(ctx, user, setup, entity.SecurityAuditEvent{ID: "not-a-uuid"}); err == nil {
		t.Fatal("stored a change without its audit")
	}
	if _, err := repo.User(ctx, user.ID); !errors.Is(err, entity.ErrUserNotFound) {
		t.Fatalf("the change survived the failed audit: %v", err)
	}
	for i := range 5 {
		event := entity.SecurityAuditEvent{ID: "33333333-3333-4333-8333-33333333333" + string(rune('0'+i)), Actor: entity.AuditActor{ID: "system:test",
			Type: entity.PrincipalSystem, DisplayName: "Test"}, Action: "test.event", ResourceType: "user", Outcome: entity.AuditAllowed,
			CreatedAt: now.Add(time.Duration(i) * time.Second)}
		if err := repo.AppendAudit(ctx, event); err != nil {
			t.Fatal(err)
		}
	}
	if _, err := store.DB.Exec(`UPDATE security_audit_events SET outcome = 'denied'`); err == nil {
		t.Fatal("audit rows can be updated")
	}
	if _, err := store.DB.Exec(`DELETE FROM security_audit_events`); err == nil {
		t.Fatal("audit rows can be deleted")
	}
	// Stable cursor pagination, newest first.
	var seen []string
	cursor := ""
	for {
		events, next, err := repo.AuditEvents(ctx, ports.AuditFilter{Action: "test.event", Limit: 2, Cursor: cursor})
		if err != nil {
			t.Fatal(err)
		}
		for _, e := range events {
			seen = append(seen, e.ID)
		}
		if next == "" {
			break
		}
		cursor = next
	}
	if len(seen) != 5 || seen[0] != "33333333-3333-4333-8333-333333333334" || seen[4] != "33333333-3333-4333-8333-333333333330" {
		t.Fatalf("pages = %v", seen)
	}
	if _, _, err := repo.AuditEvents(ctx, ports.AuditFilter{Limit: 2, Cursor: "garbage"}); !errors.Is(err, entity.ErrInvalid) {
		t.Fatalf("bad cursor: %v", err)
	}
}

func TestUserListPaginationInPostgres(t *testing.T) {
	p := newPGIdentity(t)
	ctx := context.Background()
	for _, name := range []string{"bea", "Al", "cy", "dee"} {
		if _, _, err := p.svc.CreateUser(ctx, p.admin, ports.NewUser{Username: name, DisplayName: name, Role: entity.RoleViewer}); err != nil {
			t.Fatal(err)
		}
	}
	var names []string
	cursor := ""
	for {
		users, next, err := p.svc.Users(ctx, p.admin, ports.UserFilter{Limit: 2, Cursor: cursor, Status: entity.UserPending})
		if err != nil {
			t.Fatal(err)
		}
		for _, u := range users {
			names = append(names, u.Username)
		}
		if next == "" {
			break
		}
		cursor = next
	}
	if strings.Join(names, ",") != "al,bea,cy,dee" {
		t.Fatalf("names = %v", names)
	}
	if users, _, _ := p.svc.Users(ctx, p.admin, ports.UserFilter{Query: "EE"}); len(users) != 1 || users[0].Username != "dee" {
		t.Fatalf("search = %v", users)
	}
	// An exact ID matches too (the security audit links to accounts by ID).
	dee, _, _ := p.svc.Users(ctx, p.admin, ports.UserFilter{Query: "dee"})
	if users, _, err := p.svc.Users(ctx, p.admin, ports.UserFilter{Query: strings.ToUpper(dee[0].ID)}); err != nil || len(users) != 1 ||
		users[0].ID != dee[0].ID {
		t.Fatalf("search by id = %v %v", users, err)
	}
	// A query that is not a UUID must not break the comparison.
	if _, _, err := p.svc.Users(ctx, p.admin, ports.UserFilter{Query: "not-a-uuid"}); err != nil {
		t.Fatalf("search by text: %v", err)
	}
}

// Decisions keep who made them as they were, and on whose authority the
// execution ran; the execution records its initiator.
func TestDecisionAttributionInPostgres(t *testing.T) {
	store := testStore(t)
	saveRun(t, store.DB, entity.Run{ID: "r1", Definition: entity.Definition{ID: "w"}, State: entity.Running, Created: time.Now()})
	repo := repository.NewSupervisedExecutionRepository(store.DB)
	ctx := context.Background()
	execution := startedExecution(t, repo, "r1", 1)
	next := execution
	next.Status = entity.ExecutionPaused
	next.Checkpoint.Initiator = "user:alex"
	snapshot := &entity.AuditActor{ID: "user:sam", Type: entity.PrincipalUser, DisplayName: "Sam Lee", Role: entity.RoleSupervisor}
	if _, err := repo.Apply(ctx, ports.ExecutionChange{Execution: next, ExpectedRevision: execution.Revision, Decisions: []entity.SupervisorDecision{
		{ID: uuid(40), RunID: "r1", Source: "rule", Action: "pause", Explanation: "x", Outcome: "succeeded", Actor: "supervisor", CreatedAt: time.Now()},
		{ID: uuid(41), RunID: "r1", Source: "human", Action: "stop", Explanation: "y", Outcome: "succeeded", Actor: "user:sam", ActorSnapshot: snapshot,
			InitiatedBy: "user:sam", CreatedAt: time.Now().Add(time.Millisecond)},
	}}); err != nil {
		t.Fatal(err)
	}
	decisions, err := repo.Decisions(ctx, "r1", 10, nil)
	if err != nil || len(decisions) != 2 {
		t.Fatalf("decisions: %v %v", decisions, err)
	}
	human, system := decisions[0], decisions[1]
	if human.ActorSnapshot == nil || human.ActorSnapshot.DisplayName != "Sam Lee" || human.ActorSnapshot.Role != entity.RoleSupervisor {
		t.Fatalf("human = %+v", human)
	}
	if system.ActorSnapshot != nil || system.InitiatedBy != "user:alex" {
		t.Fatalf("system = %+v", system)
	}
	var initiator string
	store.DB.QueryRow(`SELECT initiated_by FROM workflow_execution_states WHERE run_id = 'r1'`).Scan(&initiator)
	if initiator != "user:alex" {
		t.Fatalf("execution initiator = %q", initiator)
	}
}
