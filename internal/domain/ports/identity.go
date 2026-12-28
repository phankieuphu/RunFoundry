package ports

import (
	"context"
	"time"

	"runfoundry/internal/domain/entity"
)

// PasswordHasher hashes and verifies passwords (Argon2id in production).
type PasswordHasher interface {
	Hash(password string) (string, error)
	// Verify reports whether password matches hash; an error means the
	// hash could not be checked.
	Verify(hash, password string) (bool, error)
}

// UserFilter selects users; Cursor continues a previous page.
type UserFilter struct {
	Query  string
	Role   entity.UserRole
	Status entity.UserStatus
	Limit  int
	Cursor string
}

// UserUpdate changes an account; nil fields stay. ExpectedRevision must
// match the stored revision.
type UserUpdate struct {
	ID               string
	ExpectedRevision int64
	DisplayName      *string
	Email            *string
	Role             *entity.UserRole
	Status           *entity.UserStatus
	At               time.Time
}

// AuditFilter selects security audit events, newest first.
type AuditFilter struct {
	ActorID      string
	Action       string
	ResourceType string
	ResourceID   string
	Outcome      string
	Since        time.Time
	Until        time.Time
	Limit        int
	Cursor       string
}

// IdentityRepository stores users, credentials, sessions, tokens and the
// security audit. Methods that take an audit event store it in the same
// transaction as the change, so a change is never committed unaudited.
type IdentityRepository interface {
	// CreateUser stores a pending user and its setup token; it returns
	// entity.ErrUsernameExists for a taken (case-insensitive) username.
	CreateUser(ctx context.Context, user entity.Account, setup entity.SetupToken, audit entity.SecurityAuditEvent) error
	// BootstrapAdmin stores the first active administrator with a password;
	// entity.ErrBootstrapRefused when an active administrator exists.
	BootstrapAdmin(ctx context.Context, user entity.Account, passwordHash string, audit entity.SecurityAuditEvent) error
	// RecoverAdmin makes an existing user an active administrator and
	// stores a reset token, for exceptional lockout recovery.
	RecoverAdmin(ctx context.Context, username string, reset entity.SetupToken, audit entity.SecurityAuditEvent) (entity.Account, error)
	User(ctx context.Context, id string) (entity.Account, error)
	// UserByUsername returns the user and their credential (empty hash
	// when none is set yet); entity.ErrUserNotFound when unknown.
	UserByUsername(ctx context.Context, username string) (entity.Account, entity.UserCredential, error)
	Users(ctx context.Context, filter UserFilter) ([]entity.Account, string, error)
	// UpdateUser applies update with optimistic concurrency
	// (entity.ErrStaleRevision) and keeps at least one active
	// administrator (entity.ErrLastAdmin), serialized across concurrent
	// administrators. Disabling or locking an account bumps its auth
	// version and revokes its sessions and tokens.
	UpdateUser(ctx context.Context, update UserUpdate, audit func(before, after entity.Account) entity.SecurityAuditEvent) (entity.Account, error)
	// IssueSetupToken stores a single-use token, replacing the user's
	// unconsumed tokens of the same purpose.
	IssueSetupToken(ctx context.Context, token entity.SetupToken, audit entity.SecurityAuditEvent) error
	// ConsumeSetupToken atomically marks the unexpired, unconsumed token
	// with digest used, sets the password, activates a pending account,
	// bumps the auth version and revokes every session and token. Only one
	// concurrent caller succeeds; the rest get entity.ErrSetupTokenInvalid.
	ConsumeSetupToken(ctx context.Context, digest []byte, passwordHash string, at time.Time, audit func(entity.Account, entity.SetupToken) entity.SecurityAuditEvent) (entity.Account, error)
	// RecordLoginFailure counts a failed password and locks the credential
	// until lockUntil(attempts) when that is non-zero.
	RecordLoginFailure(ctx context.Context, userID string, at time.Time, lockUntil func(attempts int) time.Time) error
	// CreateSession stores a session after a successful sign-in, resets
	// the failure count and records the login.
	CreateSession(ctx context.Context, session entity.Session, audit entity.SecurityAuditEvent) error
	// SessionByDigest returns the session and its user.
	SessionByDigest(ctx context.Context, digest []byte) (entity.Session, entity.Account, error)
	TouchSession(ctx context.Context, id string, at time.Time) error
	// RevokeSession revokes one of the user's sessions; false when there
	// was no active one.
	RevokeSession(ctx context.Context, userID, sessionID string, at time.Time, audit *entity.SecurityAuditEvent) (bool, error)
	// RevokeUserSessions revokes every session of the user.
	RevokeUserSessions(ctx context.Context, userID string, at time.Time, audit entity.SecurityAuditEvent) (int, error)
	Sessions(ctx context.Context, userID string, now time.Time) ([]entity.Session, error)
	// ChangePassword stores a new hash, bumps the auth version, revokes
	// the user's other sessions, and moves keepSessionID (if any) to the
	// new auth version. Personal tokens stay; a reset revokes them.
	ChangePassword(ctx context.Context, userID, passwordHash, keepSessionID string, at time.Time, audit entity.SecurityAuditEvent) error
	Credential(ctx context.Context, userID string) (entity.UserCredential, error)
	CreateToken(ctx context.Context, token entity.PersonalAccessToken, audit entity.SecurityAuditEvent) error
	TokenByDigest(ctx context.Context, digest []byte) (entity.PersonalAccessToken, entity.Account, error)
	TouchToken(ctx context.Context, id string, at time.Time) error
	Tokens(ctx context.Context, userID string, now time.Time) ([]entity.PersonalAccessToken, error)
	RevokeToken(ctx context.Context, userID, tokenID string, at time.Time, audit entity.SecurityAuditEvent) (bool, error)
	// AppendAudit stores an event on its own, e.g. a denial whose business
	// transaction never started.
	AppendAudit(ctx context.Context, event entity.SecurityAuditEvent) error
	AuditEvents(ctx context.Context, filter AuditFilter) ([]entity.SecurityAuditEvent, string, error)
}

// IdentityMetrics records authentication and authorization telemetry.
// Labels never carry user names, IDs or tokens.
type IdentityMetrics interface {
	AuthenticationAttempt(method string, succeeded bool, duration time.Duration)
	AuthenticationRateLimited()
	AuthorizationDecision(permission string, allowed bool)
	SessionRevoked(count int)
	RoleChanged()
	UserDeactivated()
	TokenRevoked()
	AuditWriteFailed()
	AuthorizationPause()
}

// NopIdentityMetrics records nothing.
type NopIdentityMetrics struct{}

func (NopIdentityMetrics) AuthenticationAttempt(string, bool, time.Duration) {}
func (NopIdentityMetrics) AuthenticationRateLimited()                        {}
func (NopIdentityMetrics) AuthorizationDecision(string, bool)                {}
func (NopIdentityMetrics) SessionRevoked(int)                                {}
func (NopIdentityMetrics) RoleChanged()                                      {}
func (NopIdentityMetrics) UserDeactivated()                                  {}
func (NopIdentityMetrics) TokenRevoked()                                     {}
func (NopIdentityMetrics) AuditWriteFailed()                                 {}
func (NopIdentityMetrics) AuthorizationPause()                               {}

// LoginRequest is a password sign-in. Source identifies the client
// network address for throttling; Client is a sanitized device summary.
type LoginRequest struct {
	Username string
	Password string
	Source   string
	Client   string
}

// NewToken describes a personal access token to create.
type NewToken struct {
	Name      string
	Scopes    []entity.Permission
	ExpiresAt time.Time
}

// NewUser describes an account to provision.
type NewUser struct {
	Username    string
	DisplayName string
	Email       string
	Role        entity.UserRole
}

// SetupSecret is a one-time setup or reset secret, shown once.
type SetupSecret struct {
	Secret    string
	ExpiresAt time.Time
}

// UserChange is an administrator's update of an account.
type UserChange struct {
	ExpectedRevision int64
	DisplayName      *string
	Email            *string
	Role             *entity.UserRole
	Status           *entity.UserStatus
	Reason           string
}

// RoleDefinition is a role and what it grants.
type RoleDefinition struct {
	Role        entity.UserRole
	Permissions []entity.Permission
}

// IdentityService authenticates individual users and administers accounts;
// services.IdentityService implements it.
type IdentityService interface {
	Mode() entity.AuthMode
	Login(ctx context.Context, request LoginRequest) (entity.Principal, string, error)
	Logout(ctx context.Context, p entity.Principal) error
	Authenticate(ctx context.Context, secret string) (entity.Principal, error)
	AuthenticateToken(ctx context.Context, secret string) (entity.Principal, error)
	Revalidate(ctx context.Context, secret string) (entity.Principal, error)
	CompleteSetup(ctx context.Context, secret, password string) error
	ChangePassword(ctx context.Context, p entity.Principal, current, next string) error
	Sessions(ctx context.Context, p entity.Principal) ([]entity.Session, error)
	RevokeOwnSession(ctx context.Context, p entity.Principal, sessionID string) error
	CreateToken(ctx context.Context, p entity.Principal, request NewToken) (entity.PersonalAccessToken, string, error)
	Tokens(ctx context.Context, p entity.Principal) ([]entity.PersonalAccessToken, error)
	RevokeToken(ctx context.Context, p entity.Principal, tokenID string) error
	CreateUser(ctx context.Context, p entity.Principal, request NewUser) (entity.Account, SetupSecret, error)
	Users(ctx context.Context, p entity.Principal, filter UserFilter) ([]entity.Account, string, error)
	User(ctx context.Context, p entity.Principal, id string) (entity.Account, error)
	UpdateUser(ctx context.Context, p entity.Principal, id string, change UserChange) (entity.Account, error)
	IssuePasswordReset(ctx context.Context, p entity.Principal, id string) (SetupSecret, error)
	RevokeUserSessions(ctx context.Context, p entity.Principal, id string) error
	AuditEvents(ctx context.Context, p entity.Principal, filter AuditFilter) ([]entity.SecurityAuditEvent, string, error)
	ActorName(ctx context.Context, id string) (entity.AuditActor, error)
	Authorize(ctx context.Context, p entity.Principal, permission entity.Permission, resourceType, resourceID string) error
	RecordAllowed(ctx context.Context, p entity.Principal, action, resourceType, resourceID string, details map[string]string)
	RecordDenied(ctx context.Context, p entity.Principal, action, resourceType, resourceID, reason string)
	// MinPasswordLength and TokenMaxLifetime describe the policy to clients.
	MinPasswordLength() int
	TokenMaxLifetime() time.Duration
}
