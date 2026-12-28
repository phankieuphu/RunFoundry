package entity

import (
	"context"
	"errors"
	"fmt"
	"slices"
	"strings"
	"time"
)

// Individual identities and role-based permissions. See docs/openapi.yaml
// ("Identity") and docs/identity.md.

// AuthMode is how an instance authenticates callers.
type AuthMode string

const (
	// AuthModeLocal authenticates the OS user's browser (localsession).
	AuthModeLocal AuthMode = "local"
	// AuthModeSharedToken authenticates everyone holding one bearer token.
	AuthModeSharedToken AuthMode = "shared_token"
	// AuthModeMultiUser requires individual users or their personal
	// tokens; legacy credentials grant nothing.
	AuthModeMultiUser AuthMode = "multi_user"
)

// Valid reports whether m is a known mode.
func (m AuthMode) Valid() bool {
	return m == AuthModeLocal || m == AuthModeSharedToken || m == AuthModeMultiUser
}

// UserRole is one of the fixed, instance-wide roles.
type UserRole string

const (
	RoleViewer     UserRole = "viewer"
	RoleOperator   UserRole = "operator"
	RoleSupervisor UserRole = "supervisor"
	RoleAdmin      UserRole = "admin"
)

// Roles lists every role from least to most privileged.
var Roles = []UserRole{RoleViewer, RoleOperator, RoleSupervisor, RoleAdmin}

// Valid reports whether r is a known role.
func (r UserRole) Valid() bool { return slices.Contains(Roles, r) }

// Permission is a stable permission identifier shared by the backend, the
// API and the UI.
type Permission string

const (
	PermRunsRead  Permission = "runs.read"
	PermRunsStart Permission = "runs.start"

	PermSupervisionRead     Permission = "supervision.read"
	PermSupervisionActivate Permission = "supervision.activate"
	PermSupervisionStop     Permission = "supervision.stop"
	PermSupervisionResume   Permission = "supervision.resume"
	PermSupervisionRetry    Permission = "supervision.retry"
	PermSupervisionContinue Permission = "supervision.continue"
	PermSupervisionResolve  Permission = "supervision.resolve"

	PermPolicyRead            Permission = "supervision.policy.read"
	PermPolicyWrite           Permission = "supervision.policy.write"
	PermRemediationAuthorize  Permission = "supervision.remediation.authorize"
	PermUsersRead             Permission = "users.read"
	PermUsersManage           Permission = "users.manage"
	PermSessionsManage        Permission = "sessions.manage"
	PermSecurityAuditRead     Permission = "security.audit.read"
	PermCredentialsSelfManage Permission = "credentials.self.manage"
)

// Permissions lists every permission in a stable order.
var Permissions = []Permission{
	PermRunsRead, PermRunsStart,
	PermSupervisionRead, PermSupervisionActivate, PermSupervisionStop, PermSupervisionResume, PermSupervisionRetry,
	PermSupervisionContinue, PermSupervisionResolve,
	PermPolicyRead, PermPolicyWrite, PermRemediationAuthorize,
	PermUsersRead, PermUsersManage, PermSessionsManage, PermSecurityAuditRead,
	PermCredentialsSelfManage,
}

// ValidPermission reports whether p is a known permission.
func ValidPermission(p Permission) bool { return slices.Contains(Permissions, p) }

var (
	viewerPermissions = []Permission{PermRunsRead, PermSupervisionRead, PermPolicyRead, PermCredentialsSelfManage}
	operatorAdds      = []Permission{PermRunsStart, PermSupervisionActivate, PermSupervisionStop, PermSupervisionResume,
		PermSupervisionRetry, PermSupervisionContinue, PermSupervisionResolve}
	supervisorAdds = []Permission{PermPolicyWrite, PermRemediationAuthorize}
	adminAdds      = []Permission{PermUsersRead, PermUsersManage, PermSessionsManage, PermSecurityAuditRead}
)

// Permissions returns the role's permissions in the order of Permissions;
// nil for an unknown role.
func (r UserRole) Permissions() []Permission {
	var granted []Permission
	switch r {
	case RoleAdmin:
		granted = append(granted, adminAdds...)
		fallthrough
	case RoleSupervisor:
		granted = append(granted, supervisorAdds...)
		fallthrough
	case RoleOperator:
		granted = append(granted, operatorAdds...)
		fallthrough
	case RoleViewer:
		granted = append(granted, viewerPermissions...)
	default:
		return nil
	}
	return ordered(granted)
}

// Has reports whether the role grants p.
func (r UserRole) Has(p Permission) bool { return slices.Contains(r.Permissions(), p) }

// ordered returns the permissions of set in the order of Permissions,
// without duplicates or unknown values.
func ordered(set []Permission) []Permission {
	result := make([]Permission, 0, len(set))
	for _, p := range Permissions {
		if slices.Contains(set, p) {
			result = append(result, p)
		}
	}
	return result
}

// IntersectPermissions returns the permissions in both a and b.
func IntersectPermissions(a, b []Permission) []Permission {
	var both []Permission
	for _, p := range a {
		if slices.Contains(b, p) {
			both = append(both, p)
		}
	}
	return ordered(both)
}

// UserStatus is an account's lifecycle state.
type UserStatus string

const (
	UserPending  UserStatus = "pending"
	UserActive   UserStatus = "active"
	UserDisabled UserStatus = "disabled"
	UserLocked   UserStatus = "locked"
)

// Valid reports whether s is a known status.
func (s UserStatus) Valid() bool {
	return s == UserPending || s == UserActive || s == UserDisabled || s == UserLocked
}

// User is an individual account. Credentials are stored separately.
type Account struct {
	ID          string
	Username    string
	DisplayName string
	Email       string
	Status      UserStatus
	Role        UserRole
	// AuthVersion changes with credentials and security-sensitive state;
	// sessions issued under another version are invalid.
	AuthVersion int64
	// Revision changes with every update, for optimistic concurrency.
	Revision    int64
	CreatedBy   string
	CreatedAt   time.Time
	UpdatedAt   time.Time
	LastLoginAt time.Time
	DisabledAt  time.Time
}

// PrincipalID is the user's stable principal identifier.
func (u Account) PrincipalID() string { return UserPrincipalPrefix + u.ID }

// UserCredential is a user's password state.
type UserCredential struct {
	UserID            string
	PasswordHash      string
	PasswordChangedAt time.Time
	FailedAttempts    int
	LockedUntil       time.Time
}

// PrincipalKind is the kind of authenticated caller.
type PrincipalKind string

const (
	PrincipalUser          PrincipalKind = "user"
	PrincipalPersonalToken PrincipalKind = "personal_token"
	PrincipalLocal         PrincipalKind = "local"
	PrincipalSharedToken   PrincipalKind = "shared_token"
	PrincipalSystem        PrincipalKind = "system"
)

// UserPrincipalPrefix starts the principal ID of an individual user;
// personal tokens act as their owner, so they share it.
const UserPrincipalPrefix = "user:"

// Principal is an authenticated caller. ID is the stable textual form
// stored in audit and preference records ("user:<uuid>", "local",
// "token:<fingerprint>", "system:<name>").
type Principal struct {
	ID          string
	Kind        PrincipalKind
	UserID      string
	DisplayName string
	// Role is empty for legacy and system principals.
	Role        UserRole
	SessionID   string
	TokenID     string
	Permissions []Permission
	AuthVersion int64
	// SessionExpiresAt is when the session ends at the latest; zero for
	// tokens and legacy principals.
	SessionExpiresAt time.Time
	// CSRFToken must accompany browser mutations of a session principal.
	CSRFToken string
}

// Can reports whether the principal holds p.
func (p Principal) Can(p2 Permission) bool { return slices.Contains(p.Permissions, p2) }

// Individual reports whether the principal is a user or a user's token.
func (p Principal) Individual() bool {
	return p.Kind == PrincipalUser || p.Kind == PrincipalPersonalToken
}

// LegacyPrincipal is the principal of the local or shared-token modes: it
// keeps the unrestricted access those modes always had.
func LegacyPrincipal(id string) Principal {
	kind, name := PrincipalLocal, "Local user"
	if strings.HasPrefix(id, "token:") {
		kind, name = PrincipalSharedToken, "Shared token"
	}
	return Principal{ID: id, Kind: kind, DisplayName: name, Permissions: slices.Clone(Permissions)}
}

// PrincipalKindOf returns the kind a stored actor ID denotes.
func PrincipalKindOf(id string) PrincipalKind {
	switch {
	case strings.HasPrefix(id, UserPrincipalPrefix):
		return PrincipalUser
	case id == LocalPrincipal:
		return PrincipalLocal
	case strings.HasPrefix(id, "token:"):
		return PrincipalSharedToken
	}
	return PrincipalSystem
}

type principalContextKey struct{}

// WithPrincipal returns ctx carrying the authenticated caller, so services
// can check permissions without changing their signatures.
func WithPrincipal(ctx context.Context, p Principal) context.Context {
	return context.WithValue(ctx, principalContextKey{}, p)
}

// PrincipalFrom returns the caller ctx carries, if any.
func PrincipalFrom(ctx context.Context) (Principal, bool) {
	p, ok := ctx.Value(principalContextKey{}).(Principal)
	return p, ok
}

// Session is a browser session. Only a digest of its secret is stored.
type Session struct {
	ID            string
	UserID        string
	SecretDigest  []byte
	AuthVersion   int64
	CreatedAt     time.Time
	LastSeenAt    time.Time
	ExpiresAt     time.Time
	RevokedAt     time.Time
	ClientSummary string
}

// PersonalAccessToken is a user's scoped automation credential. Only a
// digest of its secret is stored.
type PersonalAccessToken struct {
	ID         string
	UserID     string
	Name       string
	Prefix     string
	Digest     []byte
	Scopes     []Permission
	CreatedAt  time.Time
	ExpiresAt  time.Time
	LastUsedAt time.Time
	RevokedAt  time.Time
}

// Purposes of a single-use setup credential.
const (
	SetupPurposeInitial = "setup"
	SetupPurposeReset   = "reset"
)

// SetupToken is a single-use, expiring credential to set a password.
type SetupToken struct {
	ID         string
	UserID     string
	Purpose    string
	Digest     []byte
	CreatedBy  string
	CreatedAt  time.Time
	ExpiresAt  time.Time
	ConsumedAt time.Time
}

// Audit outcomes.
const (
	AuditAllowed = "allowed"
	AuditDenied  = "denied"
	AuditFailed  = "failed"
)

// AuditActor is who did something, as they were at the time.
type AuditActor struct {
	ID          string        `json:"id"`
	Type        PrincipalKind `json:"type"`
	DisplayName string        `json:"displayName"`
	Role        UserRole      `json:"role,omitempty"`
}

// ActorOf returns the audit snapshot of p.
func ActorOf(p Principal) AuditActor {
	return AuditActor{ID: p.ID, Type: p.Kind, DisplayName: p.DisplayName, Role: p.Role}
}

// SecurityAuditEvent is an append-only security record. Details hold only
// allowlisted, non-secret metadata.
type SecurityAuditEvent struct {
	ID           string
	Actor        AuditActor
	InitiatedBy  *AuditActor
	Action       string
	ResourceType string
	ResourceID   string
	Outcome      string
	ReasonCode   string
	RequestID    string
	Details      map[string]string
	CreatedAt    time.Time
}

// CategoryAuthorizationRevoked is the intervention reason when the person
// responsible for a supervised execution can no longer authorize its next
// privileged operation.
const CategoryAuthorizationRevoked = "authorization_revoked"

// RequiresRemediationAuthority reports whether continuing past the
// intervention (anything but stopping) needs
// supervision.remediation.authorize: a correction the safety guard
// refused, or an execution whose responsible person lost authority.
func RequiresRemediationAuthority(i *Intervention) bool {
	if i == nil {
		return false
	}
	return i.Reason == CategoryAuthorizationRevoked || i.Details["blockedAction"] == ActionFixAndRetry
}

// CommandPermission returns the permission a supervision command needs
// against execution e.
func CommandPermission(command, resolution string, e SupervisedExecution) Permission {
	if command == CommandResolve && resolution == ResolutionStop {
		command = CommandStop
	}
	if command != CommandStop && e.Status == ExecutionPaused && RequiresRemediationAuthority(e.Intervention) {
		return PermRemediationAuthorize
	}
	switch command {
	case CommandStop:
		return PermSupervisionStop
	case CommandContinue:
		return PermSupervisionContinue
	case CommandRetry:
		return PermSupervisionRetry
	case CommandResume:
		return PermSupervisionResume
	case CommandResolve:
		return PermSupervisionResolve
	}
	return ""
}

// PermittedCommands is e.AllowedCommands() narrowed to what p may send.
func PermittedCommands(p Principal, e SupervisedExecution) []string {
	commands := []string{}
	for _, command := range e.AllowedCommands() {
		if p.Can(CommandPermission(command, "", e)) {
			commands = append(commands, command)
		}
	}
	return commands
}

// PermittedResolutions narrows an intervention's resolutions to what p
// may choose.
func PermittedResolutions(p Principal, e SupervisedExecution) []string {
	if e.Intervention == nil {
		return nil
	}
	resolutions := []string{}
	for _, resolution := range e.Intervention.AvailableResolutions {
		if p.Can(CommandPermission(CommandResolve, resolution, e)) {
			resolutions = append(resolutions, resolution)
		}
	}
	return resolutions
}

var (
	// ErrPermissionDenied marks an action the caller's role or token
	// scope does not allow. It wraps ErrActionForbidden (ACTION_FORBIDDEN).
	ErrPermissionDenied = fmt.Errorf("%w: your role does not permit this action", ErrActionForbidden)
	// ErrInvalidCredentials is the one answer to every failed sign-in, so
	// it does not reveal which accounts exist.
	ErrInvalidCredentials = errors.New("the username or password is incorrect")
	// ErrSessionExpired marks a session that ended, was revoked, or whose
	// account changed.
	ErrSessionExpired = errors.New("your session has expired; sign in again")
	ErrUsernameExists = errors.New("the username is taken")
	ErrUserNotFound   = errors.New("user not found")
	// ErrLastAdmin refuses a change that would leave no active admin.
	ErrLastAdmin   = errors.New("at least one active administrator must remain")
	ErrInvalidRole = errors.New("unknown role")
	// ErrInvalidTokenScope refuses token scopes beyond the owner's role.
	ErrInvalidTokenScope = errors.New("token scopes must be permissions your role grants")
	// ErrAuthUnavailable means identity data could not be read: requests
	// fail closed.
	ErrAuthUnavailable = errors.New("authentication is temporarily unavailable")
	// ErrCSRFInvalid marks a browser mutation without its CSRF token.
	ErrCSRFInvalid = errors.New("missing or invalid CSRF token; reload the page")
	// ErrBootstrapRefused refuses a second bootstrap.
	ErrBootstrapRefused = errors.New("an active administrator already exists; sign in as them to add users")
	// ErrSetupTokenInvalid is the one answer to a bad, used or expired
	// setup or reset secret.
	ErrSetupTokenInvalid = errors.New("this setup link is invalid or has expired; ask an administrator for a new one")
)

// RateLimitError means too many sign-in attempts; retry after RetryAfter.
type RateLimitError struct{ RetryAfter time.Duration }

func (e *RateLimitError) Error() string {
	return fmt.Sprintf("too many sign-in attempts; try again in %d seconds", int(e.RetryAfter.Seconds()+0.999))
}

// ErrAccountDisabled ends the sessions of a disabled or locked account.
var ErrAccountDisabled = fmt.Errorf("%w: the account is no longer active", ErrSessionExpired)

type requestIDContextKey struct{}

// WithRequestID returns ctx carrying the request's correlation ID.
func WithRequestID(ctx context.Context, id string) context.Context {
	return context.WithValue(ctx, requestIDContextKey{}, id)
}

// RequestIDFrom returns the correlation ID ctx carries, or "".
func RequestIDFrom(ctx context.Context) string {
	id, _ := ctx.Value(requestIDContextKey{}).(string)
	return id
}
