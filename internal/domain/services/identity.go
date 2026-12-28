package services

import (
	"context"
	"crypto/hmac"
	"crypto/rand"
	"crypto/sha256"
	"encoding/base64"
	"encoding/hex"
	"errors"
	"fmt"
	"log/slog"
	"regexp"
	"strings"
	"sync"
	"time"
	"unicode"
	"unicode/utf8"

	"runfoundry/internal/domain/entity"
	"runfoundry/internal/domain/ports"
)

// IdentityOptions configures IdentityService; zero values take the
// documented defaults.
type IdentityOptions struct {
	Mode   entity.AuthMode
	Hasher ports.PasswordHasher
	Now    func() time.Time
	Logger *slog.Logger
	// SessionIdle ends a session unused this long (30 minutes);
	// SessionAbsolute ends every session this long after sign-in (12 hours).
	SessionIdle     time.Duration
	SessionAbsolute time.Duration
	// SetupTTL and ResetTTL bound setup and reset secrets (30 minutes).
	SetupTTL time.Duration
	ResetTTL time.Duration
	// TokenMaxLifetime bounds personal access tokens (90 days).
	TokenMaxLifetime time.Duration
	// MinPasswordLength is the minimum password length in characters (15).
	MinPasswordLength int
	// LockThreshold failed passwords lock an account for LockBase,
	// doubling with every further failure up to LockMax.
	LockThreshold int
	LockBase      time.Duration
	LockMax       time.Duration
	// SourceAttempts failed sign-ins per source, and AccountAttempts per
	// username, within AttemptWindow are allowed before throttling.
	SourceAttempts  int
	AccountAttempts int
	AttemptWindow   time.Duration
	Metrics         ports.IdentityMetrics
}

// Secret prefixes identify a credential's kind in logs and scanners
// without revealing it.
const (
	sessionSecretPrefix = "rfs_"
	tokenSecretPrefix   = "rfp_"
	setupSecretPrefix   = "rfu_"
	maxPasswordBytes    = 1024
	maxReasonLength     = 500
	touchInterval       = time.Minute
)

var usernamePattern = regexp.MustCompile(`^[a-z0-9][a-z0-9._-]{1,63}$`)

// IdentityService authenticates individual users, manages their sessions,
// tokens and accounts, and evaluates permissions. It is the authority for
// authorization; the HTTP layer and the supervision services ask it.
type IdentityService struct {
	repo    ports.IdentityRepository
	opts    IdentityOptions
	log     *slog.Logger
	limiter *attemptLimiter
	// dummyHash equalizes the time of sign-ins for unknown users.
	dummyHash string
}

// NewIdentityService returns the service.
func NewIdentityService(repo ports.IdentityRepository, opts IdentityOptions) (*IdentityService, error) {
	if opts.Hasher == nil {
		return nil, errors.New("identity: a password hasher is required")
	}
	if opts.Mode == "" {
		opts.Mode = entity.AuthModeMultiUser
	}
	if opts.Now == nil {
		opts.Now = time.Now
	}
	if opts.Logger == nil {
		opts.Logger = slog.Default()
	}
	defaults := []struct {
		value *time.Duration
		def   time.Duration
	}{
		{&opts.SessionIdle, 30 * time.Minute}, {&opts.SessionAbsolute, 12 * time.Hour}, {&opts.SetupTTL, 30 * time.Minute},
		{&opts.ResetTTL, 30 * time.Minute}, {&opts.TokenMaxLifetime, 90 * 24 * time.Hour}, {&opts.LockBase, time.Minute},
		{&opts.LockMax, 15 * time.Minute}, {&opts.AttemptWindow, 5 * time.Minute},
	}
	for _, d := range defaults {
		if *d.value <= 0 {
			*d.value = d.def
		}
	}
	if opts.MinPasswordLength <= 0 {
		opts.MinPasswordLength = 15
	}
	if opts.LockThreshold <= 0 {
		opts.LockThreshold = 5
	}
	if opts.SourceAttempts <= 0 {
		opts.SourceAttempts = 20
	}
	if opts.AccountAttempts <= 0 {
		opts.AccountAttempts = 10
	}
	if opts.Metrics == nil {
		opts.Metrics = ports.NopIdentityMetrics{}
	}
	dummy, err := opts.Hasher.Hash("runfoundry-dummy-password-for-timing")
	if err != nil {
		return nil, fmt.Errorf("identity: hash: %w", err)
	}
	return &IdentityService{repo: repo, opts: opts, log: opts.Logger, dummyHash: dummy,
		limiter: &attemptLimiter{entries: make(map[string]*attempts), window: opts.AttemptWindow}}, nil
}

// Mode returns the configured authentication mode.
func (s *IdentityService) Mode() entity.AuthMode { return s.opts.Mode }

func (s *IdentityService) now() time.Time { return s.opts.Now().UTC() }

// ---- Credentials ----

func newSecret(prefix string) (string, []byte, error) {
	var b [32]byte
	if _, err := rand.Read(b[:]); err != nil {
		return "", nil, err
	}
	secret := prefix + base64.RawURLEncoding.EncodeToString(b[:])
	return secret, SecretDigest(secret), nil
}

// SecretDigest is the stored form of a session, token or setup secret.
func SecretDigest(secret string) []byte {
	sum := sha256.Sum256([]byte(secret))
	return sum[:]
}

// CSRFToken derives a session's CSRF token from its digest: the browser
// learns it only from same-origin responses.
func CSRFToken(digest []byte) string {
	mac := hmac.New(sha256.New, digest)
	mac.Write([]byte("runfoundry-csrf-v1"))
	return hex.EncodeToString(mac.Sum(nil))
}

func (s *IdentityService) checkPassword(password, username string) error {
	switch {
	case utf8.RuneCountInString(password) < s.opts.MinPasswordLength:
		return fmt.Errorf("%w: the password must be at least %d characters", entity.ErrInvalid, s.opts.MinPasswordLength)
	case len(password) > maxPasswordBytes:
		return fmt.Errorf("%w: the password must be at most %d bytes", entity.ErrInvalid, maxPasswordBytes)
	case strings.TrimSpace(password) == "":
		return fmt.Errorf("%w: the password must not be blank", entity.ErrInvalid)
	case username != "" && strings.EqualFold(strings.TrimSpace(password), username):
		return fmt.Errorf("%w: the password must not be the username", entity.ErrInvalid)
	}
	return nil
}

// unavailable maps a storage failure to ErrAuthUnavailable, keeping the
// domain errors callers act on.
func unavailable(err error) error {
	for _, known := range []error{entity.ErrUserNotFound, entity.ErrUsernameExists, entity.ErrLastAdmin, entity.ErrStaleRevision,
		entity.ErrSetupTokenInvalid, entity.ErrBootstrapRefused, entity.ErrInvalid, entity.ErrSessionExpired} {
		if errors.Is(err, known) {
			return err
		}
	}
	return fmt.Errorf("%w: %v", entity.ErrAuthUnavailable, err)
}

// ---- Principals ----

func userPrincipal(user entity.Account) entity.Principal {
	return entity.Principal{ID: user.PrincipalID(), Kind: entity.PrincipalUser, UserID: user.ID, DisplayName: user.DisplayName,
		Role: user.Role, Permissions: user.Role.Permissions(), AuthVersion: user.AuthVersion}
}

// sessionPrincipal checks a session against its user and returns the
// principal it authenticates.
func (s *IdentityService) sessionPrincipal(session entity.Session, user entity.Account, now time.Time) (entity.Principal, error) {
	switch {
	case !session.RevokedAt.IsZero(), !now.Before(session.ExpiresAt), now.Sub(session.LastSeenAt) >= s.opts.SessionIdle:
		return entity.Principal{}, entity.ErrSessionExpired
	case user.Status != entity.UserActive:
		return entity.Principal{}, entity.ErrAccountDisabled
	case session.AuthVersion != user.AuthVersion:
		return entity.Principal{}, entity.ErrSessionExpired
	}
	p := userPrincipal(user)
	p.SessionID = session.ID
	p.SessionExpiresAt = session.ExpiresAt
	if idleEnd := session.LastSeenAt.Add(s.opts.SessionIdle); idleEnd.Before(p.SessionExpiresAt) && now.Sub(session.LastSeenAt) < touchInterval {
		// The session ends at its idle deadline unless used again.
		p.SessionExpiresAt = now.Add(s.opts.SessionIdle)
	}
	p.CSRFToken = CSRFToken(session.SecretDigest)
	return p, nil
}

// Authenticate returns the principal of a browser session secret and
// records the use. Every failure is entity.ErrSessionExpired (or
// ErrAccountDisabled), except storage failures: ErrAuthUnavailable.
func (s *IdentityService) Authenticate(ctx context.Context, secret string) (entity.Principal, error) {
	return s.authenticateSession(ctx, secret, true)
}

// Revalidate checks a session again without extending it (for event
// streams, which must not keep an idle session alive).
func (s *IdentityService) Revalidate(ctx context.Context, secret string) (entity.Principal, error) {
	if strings.HasPrefix(secret, tokenSecretPrefix) {
		return s.authenticateToken(ctx, secret, false)
	}
	return s.authenticateSession(ctx, secret, false)
}

func (s *IdentityService) authenticateSession(ctx context.Context, secret string, touch bool) (entity.Principal, error) {
	if !strings.HasPrefix(secret, sessionSecretPrefix) || len(secret) > 128 {
		return entity.Principal{}, entity.ErrSessionExpired
	}
	session, user, err := s.repo.SessionByDigest(ctx, SecretDigest(secret))
	if errors.Is(err, entity.ErrSessionExpired) || errors.Is(err, entity.ErrUserNotFound) {
		return entity.Principal{}, entity.ErrSessionExpired
	}
	if err != nil {
		return entity.Principal{}, unavailable(err)
	}
	now := s.now()
	p, err := s.sessionPrincipal(session, user, now)
	if err != nil {
		return entity.Principal{}, err
	}
	if touch && now.Sub(session.LastSeenAt) >= touchInterval {
		if err := s.repo.TouchSession(ctx, session.ID, now); err != nil {
			s.log.Warn("could not record session use", "error", err)
		}
	}
	return p, nil
}

// AuthenticateToken returns the principal of a personal access token: its
// owner's current role narrowed to the token's scopes.
func (s *IdentityService) AuthenticateToken(ctx context.Context, secret string) (entity.Principal, error) {
	return s.authenticateToken(ctx, secret, true)
}

func (s *IdentityService) authenticateToken(ctx context.Context, secret string, touch bool) (entity.Principal, error) {
	if !strings.HasPrefix(secret, tokenSecretPrefix) || len(secret) > 128 {
		return entity.Principal{}, entity.ErrUnauthenticated
	}
	token, user, err := s.repo.TokenByDigest(ctx, SecretDigest(secret))
	if errors.Is(err, entity.ErrSessionExpired) || errors.Is(err, entity.ErrUserNotFound) {
		return entity.Principal{}, entity.ErrUnauthenticated
	}
	if err != nil {
		return entity.Principal{}, unavailable(err)
	}
	now := s.now()
	if !token.RevokedAt.IsZero() || !now.Before(token.ExpiresAt) || user.Status != entity.UserActive {
		return entity.Principal{}, entity.ErrUnauthenticated
	}
	p := userPrincipal(user)
	p.Kind = entity.PrincipalPersonalToken
	p.TokenID = token.ID
	p.Permissions = entity.IntersectPermissions(p.Permissions, token.Scopes)
	if touch && now.Sub(token.LastUsedAt) >= touchInterval {
		if err := s.repo.TouchToken(ctx, token.ID, now); err != nil {
			s.log.Warn("could not record token use", "error", err)
		}
	}
	return p, nil
}

// ---- Sign-in ----

// Login checks a password and starts a session, returning its principal
// and secret. Failures are entity.ErrInvalidCredentials whatever the
// cause, or *entity.RateLimitError when throttled.
func (s *IdentityService) Login(ctx context.Context, request ports.LoginRequest) (entity.Principal, string, error) {
	started := s.now()
	principal, secret, err := s.login(ctx, request)
	s.opts.Metrics.AuthenticationAttempt("password", err == nil, time.Since(started))
	return principal, secret, err
}

func (s *IdentityService) login(ctx context.Context, request ports.LoginRequest) (entity.Principal, string, error) {
	now := s.now()
	username := strings.ToLower(strings.TrimSpace(request.Username))
	if wait := s.limiter.blocked(now, "source:"+request.Source, s.opts.SourceAttempts, "account:"+username, s.opts.AccountAttempts); wait > 0 {
		s.opts.Metrics.AuthenticationRateLimited()
		return entity.Principal{}, "", &entity.RateLimitError{RetryAfter: wait}
	}
	fail := func(user entity.Account, reason string) (entity.Principal, string, error) {
		s.limiter.fail(now, "source:"+request.Source, "account:"+username)
		event := s.event(ctx, entity.AuditActor{ID: "anonymous", Type: entity.PrincipalSystem, DisplayName: "Anonymous"},
			"auth.login", "user", user.ID, entity.AuditFailed, reason, nil)
		s.appendAudit(ctx, event)
		return entity.Principal{}, "", entity.ErrInvalidCredentials
	}
	if username == "" || request.Password == "" || len(request.Password) > maxPasswordBytes {
		return fail(entity.Account{}, "invalid_request")
	}
	user, credential, err := s.repo.UserByUsername(ctx, username)
	if errors.Is(err, entity.ErrUserNotFound) {
		_, _ = s.opts.Hasher.Verify(s.dummyHash, request.Password)
		return fail(entity.Account{}, "invalid_credentials")
	}
	if err != nil {
		return entity.Principal{}, "", unavailable(err)
	}
	if credential.LockedUntil.After(now) {
		s.opts.Metrics.AuthenticationRateLimited()
		return entity.Principal{}, "", &entity.RateLimitError{RetryAfter: credential.LockedUntil.Sub(now)}
	}
	hash := credential.PasswordHash
	if hash == "" {
		hash = s.dummyHash
	}
	ok, err := s.opts.Hasher.Verify(hash, request.Password)
	if err != nil {
		return entity.Principal{}, "", unavailable(err)
	}
	if !ok || credential.PasswordHash == "" {
		if err := s.repo.RecordLoginFailure(ctx, user.ID, now, s.lockUntil(now)); err != nil {
			return entity.Principal{}, "", unavailable(err)
		}
		return fail(user, "invalid_credentials")
	}
	if user.Status != entity.UserActive {
		return fail(user, "account_"+string(user.Status))
	}
	secret, digest, err := newSecret(sessionSecretPrefix)
	if err != nil {
		return entity.Principal{}, "", err
	}
	id, err := newUUID()
	if err != nil {
		return entity.Principal{}, "", err
	}
	session := entity.Session{ID: id, UserID: user.ID, SecretDigest: digest, AuthVersion: user.AuthVersion, CreatedAt: now,
		LastSeenAt: now, ExpiresAt: now.Add(s.opts.SessionAbsolute), ClientSummary: sanitizeText(request.Client, 200)}
	p := userPrincipal(user)
	event := s.event(ctx, entity.ActorOf(p), "auth.login", "session", id, entity.AuditAllowed, "", nil)
	if err := s.repo.CreateSession(ctx, session, event); err != nil {
		return entity.Principal{}, "", unavailable(err)
	}
	s.limiter.succeed("account:" + username)
	principal, err := s.sessionPrincipal(session, user, now)
	return principal, secret, err
}

func (s *IdentityService) lockUntil(now time.Time) func(int) time.Time {
	return func(failures int) time.Time {
		if failures < s.opts.LockThreshold {
			return time.Time{}
		}
		lock := s.opts.LockBase
		for i := s.opts.LockThreshold; i < failures && lock < s.opts.LockMax; i++ {
			lock *= 2
		}
		return now.Add(min(lock, s.opts.LockMax))
	}
}

// Logout revokes the caller's session.
func (s *IdentityService) Logout(ctx context.Context, p entity.Principal) error {
	if p.SessionID == "" {
		return nil
	}
	event := s.event(ctx, entity.ActorOf(p), "auth.logout", "session", p.SessionID, entity.AuditAllowed, "", nil)
	_, err := s.repo.RevokeSession(ctx, p.UserID, p.SessionID, s.now(), &event)
	if err != nil {
		return unavailable(err)
	}
	return nil
}

// CompleteSetup consumes a setup or reset secret and sets the password.
// Every session and token of the account ends.
func (s *IdentityService) CompleteSetup(ctx context.Context, secret, password string) error {
	if !strings.HasPrefix(secret, setupSecretPrefix) || len(secret) > 128 {
		return entity.ErrSetupTokenInvalid
	}
	if err := s.checkPassword(password, ""); err != nil {
		return err
	}
	hash, err := s.opts.Hasher.Hash(password)
	if err != nil {
		return err
	}
	_, err = s.repo.ConsumeSetupToken(ctx, SecretDigest(secret), hash, s.now(), func(user entity.Account, token entity.SetupToken) entity.SecurityAuditEvent {
		return s.event(ctx, entity.ActorOf(userPrincipal(user)), "auth."+token.Purpose+".complete", "user", user.ID, entity.AuditAllowed, "", nil)
	})
	if err != nil {
		return unavailable(err)
	}
	return nil
}

// ChangePassword changes the caller's password after checking the current
// one; the caller's other sessions end.
func (s *IdentityService) ChangePassword(ctx context.Context, p entity.Principal, current, next string) error {
	if p.Kind != entity.PrincipalUser {
		return fmt.Errorf("%w: sign in with a password to change it", entity.ErrPermissionDenied)
	}
	credential, err := s.repo.Credential(ctx, p.UserID)
	if err != nil {
		return unavailable(err)
	}
	ok, err := s.opts.Hasher.Verify(credential.PasswordHash, current)
	if err != nil {
		return unavailable(err)
	}
	if !ok {
		return entity.ErrInvalidCredentials
	}
	user, err := s.repo.User(ctx, p.UserID)
	if err != nil {
		return unavailable(err)
	}
	if err := s.checkPassword(next, user.Username); err != nil {
		return err
	}
	hash, err := s.opts.Hasher.Hash(next)
	if err != nil {
		return err
	}
	event := s.event(ctx, entity.ActorOf(p), "auth.password.change", "user", p.UserID, entity.AuditAllowed, "", nil)
	if err := s.repo.ChangePassword(ctx, p.UserID, hash, p.SessionID, s.now(), event); err != nil {
		return unavailable(err)
	}
	return nil
}

// Sessions lists the caller's active sessions.
func (s *IdentityService) Sessions(ctx context.Context, p entity.Principal) ([]entity.Session, error) {
	if !p.Individual() {
		return nil, entity.ErrPermissionDenied
	}
	sessions, err := s.repo.Sessions(ctx, p.UserID, s.now())
	if err != nil {
		return nil, unavailable(err)
	}
	return sessions, nil
}

// RevokeOwnSession ends one of the caller's sessions.
func (s *IdentityService) RevokeOwnSession(ctx context.Context, p entity.Principal, sessionID string) error {
	if !p.Individual() || !p.Can(entity.PermCredentialsSelfManage) {
		return entity.ErrPermissionDenied
	}
	event := s.event(ctx, entity.ActorOf(p), "session.revoke", "session", sessionID, entity.AuditAllowed, "", nil)
	revoked, err := s.repo.RevokeSession(ctx, p.UserID, sessionID, s.now(), &event)
	if err != nil {
		return unavailable(err)
	}
	if !revoked {
		return fmt.Errorf("%w: no such active session", entity.ErrNotFound)
	}
	s.opts.Metrics.SessionRevoked(1)
	return nil
}

// ---- Personal access tokens ----

// CreateToken creates a personal access token for the caller, signed in
// with a password: a token cannot mint tokens. Scopes must be permissions
// the caller's role grants. The secret is returned only here.
func (s *IdentityService) CreateToken(ctx context.Context, p entity.Principal, request ports.NewToken) (entity.PersonalAccessToken, string, error) {
	if p.Kind != entity.PrincipalUser || !p.Can(entity.PermCredentialsSelfManage) {
		return entity.PersonalAccessToken{}, "", fmt.Errorf("%w: sign in with a password to create tokens", entity.ErrPermissionDenied)
	}
	name := strings.TrimSpace(request.Name)
	if name == "" || utf8.RuneCountInString(name) > 100 || hasControl(name) {
		return entity.PersonalAccessToken{}, "", fmt.Errorf("%w: name must be 1 to 100 printable characters", entity.ErrInvalid)
	}
	if len(request.Scopes) == 0 {
		return entity.PersonalAccessToken{}, "", fmt.Errorf("%w: choose at least one scope", entity.ErrInvalidTokenScope)
	}
	for _, scope := range request.Scopes {
		if !entity.ValidPermission(scope) || !p.Can(scope) {
			return entity.PersonalAccessToken{}, "", fmt.Errorf("%w: %q", entity.ErrInvalidTokenScope, scope)
		}
	}
	now := s.now()
	expires := request.ExpiresAt.UTC()
	if expires.IsZero() {
		expires = now.Add(s.opts.TokenMaxLifetime)
	}
	if !expires.After(now) || expires.After(now.Add(s.opts.TokenMaxLifetime)) {
		return entity.PersonalAccessToken{}, "", fmt.Errorf("%w: expiresAt must be in the future and at most %d days away",
			entity.ErrInvalid, int(s.opts.TokenMaxLifetime.Hours()/24))
	}
	secret, digest, err := newSecret(tokenSecretPrefix)
	if err != nil {
		return entity.PersonalAccessToken{}, "", err
	}
	id, err := newUUID()
	if err != nil {
		return entity.PersonalAccessToken{}, "", err
	}
	token := entity.PersonalAccessToken{ID: id, UserID: p.UserID, Name: name, Prefix: secret[:len(tokenSecretPrefix)+6], Digest: digest,
		Scopes: entity.IntersectPermissions(entity.Permissions, request.Scopes), CreatedAt: now, ExpiresAt: expires}
	event := s.event(ctx, entity.ActorOf(p), "token.create", "token", id, entity.AuditAllowed, "",
		map[string]string{"scopes": joinPermissions(token.Scopes)})
	if err := s.repo.CreateToken(ctx, token, event); err != nil {
		return entity.PersonalAccessToken{}, "", unavailable(err)
	}
	return token, secret, nil
}

// Tokens lists the caller's active tokens.
func (s *IdentityService) Tokens(ctx context.Context, p entity.Principal) ([]entity.PersonalAccessToken, error) {
	if !p.Individual() {
		return nil, entity.ErrPermissionDenied
	}
	tokens, err := s.repo.Tokens(ctx, p.UserID, s.now())
	if err != nil {
		return nil, unavailable(err)
	}
	return tokens, nil
}

// RevokeToken revokes one of the caller's tokens.
func (s *IdentityService) RevokeToken(ctx context.Context, p entity.Principal, tokenID string) error {
	if !p.Individual() || !p.Can(entity.PermCredentialsSelfManage) {
		return entity.ErrPermissionDenied
	}
	event := s.event(ctx, entity.ActorOf(p), "token.revoke", "token", tokenID, entity.AuditAllowed, "", nil)
	revoked, err := s.repo.RevokeToken(ctx, p.UserID, tokenID, s.now(), event)
	if err != nil {
		return unavailable(err)
	}
	if !revoked {
		return fmt.Errorf("%w: no such active token", entity.ErrNotFound)
	}
	s.opts.Metrics.TokenRevoked()
	return nil
}

// ---- Administration ----

func (s *IdentityService) require(ctx context.Context, p entity.Principal, permission entity.Permission, resourceType, resourceID string) error {
	return s.Authorize(ctx, p, permission, resourceType, resourceID)
}

func validProfile(displayName, email string) error {
	if displayName == "" || utf8.RuneCountInString(displayName) > 100 || hasControl(displayName) {
		return fmt.Errorf("%w: displayName must be 1 to 100 printable characters", entity.ErrInvalid)
	}
	if email != "" && (len(email) > 254 || !strings.Contains(email, "@") || strings.ContainsAny(email, " \t\r\n<>") || hasControl(email)) {
		return fmt.Errorf("%w: email is not a valid address", entity.ErrInvalid)
	}
	return nil
}

// CreateUser provisions a pending account and returns its one-time setup
// secret.
func (s *IdentityService) CreateUser(ctx context.Context, p entity.Principal, request ports.NewUser) (entity.Account, ports.SetupSecret, error) {
	if err := s.require(ctx, p, entity.PermUsersManage, "user", ""); err != nil {
		return entity.Account{}, ports.SetupSecret{}, err
	}
	username := strings.ToLower(strings.TrimSpace(request.Username))
	if !usernamePattern.MatchString(username) {
		return entity.Account{}, ports.SetupSecret{}, fmt.Errorf("%w: username must be 2 to 64 of a-z, 0-9, '.', '_' or '-', starting with a letter or digit", entity.ErrInvalid)
	}
	displayName, email := strings.TrimSpace(request.DisplayName), strings.TrimSpace(request.Email)
	if err := validProfile(displayName, email); err != nil {
		return entity.Account{}, ports.SetupSecret{}, err
	}
	if !request.Role.Valid() {
		return entity.Account{}, ports.SetupSecret{}, entity.ErrInvalidRole
	}
	now := s.now()
	id, err := newUUID()
	if err != nil {
		return entity.Account{}, ports.SetupSecret{}, err
	}
	user := entity.Account{ID: id, Username: username, DisplayName: displayName, Email: email, Status: entity.UserPending,
		Role: request.Role, AuthVersion: 1, Revision: 1, CreatedBy: p.ID, CreatedAt: now, UpdatedAt: now}
	token, secret, err := s.newSetupToken(user.ID, entity.SetupPurposeInitial, p.ID, now)
	if err != nil {
		return entity.Account{}, ports.SetupSecret{}, err
	}
	event := s.event(ctx, entity.ActorOf(p), "user.create", "user", id, entity.AuditAllowed, "", map[string]string{"role": string(user.Role)})
	if err := s.repo.CreateUser(ctx, user, token, event); err != nil {
		return entity.Account{}, ports.SetupSecret{}, unavailable(err)
	}
	return user, ports.SetupSecret{Secret: secret, ExpiresAt: token.ExpiresAt}, nil
}

func (s *IdentityService) newSetupToken(userID, purpose, createdBy string, now time.Time) (entity.SetupToken, string, error) {
	secret, digest, err := newSecret(setupSecretPrefix)
	if err != nil {
		return entity.SetupToken{}, "", err
	}
	id, err := newUUID()
	if err != nil {
		return entity.SetupToken{}, "", err
	}
	ttl := s.opts.SetupTTL
	if purpose == entity.SetupPurposeReset {
		ttl = s.opts.ResetTTL
	}
	return entity.SetupToken{ID: id, UserID: userID, Purpose: purpose, Digest: digest, CreatedBy: createdBy, CreatedAt: now,
		ExpiresAt: now.Add(ttl)}, secret, nil
}

// Users lists accounts.
func (s *IdentityService) Users(ctx context.Context, p entity.Principal, filter ports.UserFilter) ([]entity.Account, string, error) {
	if err := s.require(ctx, p, entity.PermUsersRead, "user", ""); err != nil {
		return nil, "", err
	}
	if filter.Role != "" && !filter.Role.Valid() {
		return nil, "", entity.ErrInvalidRole
	}
	if filter.Status != "" && !filter.Status.Valid() {
		return nil, "", fmt.Errorf("%w: unknown status", entity.ErrInvalid)
	}
	if filter.Limit <= 0 || filter.Limit > 200 {
		filter.Limit = 50
	}
	users, next, err := s.repo.Users(ctx, filter)
	if err != nil {
		return nil, "", unavailable(err)
	}
	return users, next, nil
}

// User returns one account.
func (s *IdentityService) User(ctx context.Context, p entity.Principal, id string) (entity.Account, error) {
	if err := s.require(ctx, p, entity.PermUsersRead, "user", id); err != nil {
		return entity.Account{}, err
	}
	user, err := s.repo.User(ctx, id)
	if err != nil {
		return entity.Account{}, unavailable(err)
	}
	return user, nil
}

// UpdateUser changes an account's profile, role or status. A pending
// account becomes active only by completing setup.
func (s *IdentityService) UpdateUser(ctx context.Context, p entity.Principal, id string, change ports.UserChange) (entity.Account, error) {
	if err := s.require(ctx, p, entity.PermUsersManage, "user", id); err != nil {
		return entity.Account{}, err
	}
	if change.ExpectedRevision < 1 {
		return entity.Account{}, fmt.Errorf("%w: expectedRevision must be a positive revision", entity.ErrInvalid)
	}
	update := ports.UserUpdate{ID: id, ExpectedRevision: change.ExpectedRevision, Role: change.Role, Status: change.Status, At: s.now()}
	if change.DisplayName != nil {
		name := strings.TrimSpace(*change.DisplayName)
		if err := validProfile(name, ""); err != nil {
			return entity.Account{}, err
		}
		update.DisplayName = &name
	}
	if change.Email != nil {
		email := strings.TrimSpace(*change.Email)
		if err := validProfile("x", email); err != nil {
			return entity.Account{}, err
		}
		update.Email = &email
	}
	if change.Role != nil && !change.Role.Valid() {
		return entity.Account{}, entity.ErrInvalidRole
	}
	if change.Status != nil && *change.Status != entity.UserActive && *change.Status != entity.UserDisabled && *change.Status != entity.UserLocked {
		return entity.Account{}, fmt.Errorf("%w: status can be set to active, disabled or locked", entity.ErrInvalid)
	}
	if update.DisplayName == nil && update.Email == nil && update.Role == nil && update.Status == nil {
		return entity.Account{}, fmt.Errorf("%w: nothing to change", entity.ErrInvalid)
	}
	reason := sanitizeText(change.Reason, maxReasonLength)
	updated, err := s.repo.UpdateUser(ctx, update, func(before, after entity.Account) entity.SecurityAuditEvent {
		details := map[string]string{}
		if before.Role != after.Role {
			details["roleFrom"], details["roleTo"] = string(before.Role), string(after.Role)
		}
		if before.Status != after.Status {
			details["statusFrom"], details["statusTo"] = string(before.Status), string(after.Status)
		}
		if before.DisplayName != after.DisplayName || before.Email != after.Email {
			details["profile"] = "changed"
		}
		if reason != "" {
			details["reason"] = reason
		}
		return s.event(ctx, entity.ActorOf(p), "user.update", "user", id, entity.AuditAllowed, "", details)
	})
	if err != nil {
		if errors.Is(err, entity.ErrLastAdmin) {
			s.appendAudit(ctx, s.event(ctx, entity.ActorOf(p), "user.update", "user", id, entity.AuditDenied, "last_admin_required", nil))
		}
		return entity.Account{}, unavailable(err)
	}
	if change.Role != nil {
		s.opts.Metrics.RoleChanged()
	}
	if change.Status != nil && *change.Status != entity.UserActive {
		s.opts.Metrics.UserDeactivated()
	}
	return updated, nil
}

// IssuePasswordReset returns a one-time secret with which the user sets a
// new password; a pending user gets a fresh setup secret instead.
func (s *IdentityService) IssuePasswordReset(ctx context.Context, p entity.Principal, id string) (ports.SetupSecret, error) {
	if err := s.require(ctx, p, entity.PermUsersManage, "user", id); err != nil {
		return ports.SetupSecret{}, err
	}
	user, err := s.repo.User(ctx, id)
	if err != nil {
		return ports.SetupSecret{}, unavailable(err)
	}
	if user.Status == entity.UserDisabled {
		return ports.SetupSecret{}, fmt.Errorf("%w: reactivate the account before resetting its password", entity.ErrInvalidTransition)
	}
	purpose := entity.SetupPurposeReset
	if user.Status == entity.UserPending {
		purpose = entity.SetupPurposeInitial
	}
	token, secret, err := s.newSetupToken(id, purpose, p.ID, s.now())
	if err != nil {
		return ports.SetupSecret{}, err
	}
	event := s.event(ctx, entity.ActorOf(p), "user."+purpose+".issue", "user", id, entity.AuditAllowed, "", nil)
	if err := s.repo.IssueSetupToken(ctx, token, event); err != nil {
		return ports.SetupSecret{}, unavailable(err)
	}
	return ports.SetupSecret{Secret: secret, ExpiresAt: token.ExpiresAt}, nil
}

// RevokeUserSessions ends every session of a user.
func (s *IdentityService) RevokeUserSessions(ctx context.Context, p entity.Principal, id string) error {
	if err := s.require(ctx, p, entity.PermSessionsManage, "user", id); err != nil {
		return err
	}
	if _, err := s.repo.User(ctx, id); err != nil {
		return unavailable(err)
	}
	event := s.event(ctx, entity.ActorOf(p), "user.sessions.revoke", "user", id, entity.AuditAllowed, "", nil)
	count, err := s.repo.RevokeUserSessions(ctx, id, s.now(), event)
	if err != nil {
		return unavailable(err)
	}
	s.opts.Metrics.SessionRevoked(count)
	return nil
}

// AuditEvents lists security audit events.
func (s *IdentityService) AuditEvents(ctx context.Context, p entity.Principal, filter ports.AuditFilter) ([]entity.SecurityAuditEvent, string, error) {
	if err := s.require(ctx, p, entity.PermSecurityAuditRead, "audit", ""); err != nil {
		return nil, "", err
	}
	if filter.Outcome != "" && filter.Outcome != entity.AuditAllowed && filter.Outcome != entity.AuditDenied && filter.Outcome != entity.AuditFailed {
		return nil, "", fmt.Errorf("%w: outcome must be allowed, denied or failed", entity.ErrInvalid)
	}
	if filter.Limit <= 0 || filter.Limit > 200 {
		filter.Limit = 50
	}
	events, next, err := s.repo.AuditEvents(ctx, filter)
	if err != nil {
		return nil, "", unavailable(err)
	}
	return events, next, nil
}

// ActorName returns a display name for a stored actor ID: the user's
// current display name, or a label for legacy and system actors.
func (s *IdentityService) ActorName(ctx context.Context, id string) (entity.AuditActor, error) {
	actor := entity.AuditActor{ID: id, Type: entity.PrincipalKindOf(id)}
	switch actor.Type {
	case entity.PrincipalUser:
		user, err := s.repo.User(ctx, strings.TrimPrefix(id, entity.UserPrincipalPrefix))
		if err != nil {
			actor.DisplayName = "Unknown user"
			return actor, err
		}
		actor.DisplayName, actor.Role = user.DisplayName, user.Role
	case entity.PrincipalLocal:
		actor.DisplayName = "Local user"
	case entity.PrincipalSharedToken:
		actor.DisplayName = "Shared token"
	default:
		actor.DisplayName = systemActorName(id)
	}
	return actor, nil
}

func systemActorName(id string) string {
	switch id {
	case "supervisor", "system:supervisor":
		return "Supervisor"
	case "run-controls":
		return "Run controls"
	case "system:scheduler":
		return "Scheduler"
	case "system:recovery":
		return "Recovery"
	}
	return "System"
}

// ---- Local administration ----

// BootstrapAdmin creates the first administrator from a trusted local
// context (the users bootstrap-admin command). It refuses when an active
// administrator exists.
func (s *IdentityService) BootstrapAdmin(ctx context.Context, request ports.NewUser, password string) (entity.Account, error) {
	username := strings.ToLower(strings.TrimSpace(request.Username))
	if !usernamePattern.MatchString(username) {
		return entity.Account{}, fmt.Errorf("%w: username must be 2 to 64 of a-z, 0-9, '.', '_' or '-'", entity.ErrInvalid)
	}
	displayName := strings.TrimSpace(request.DisplayName)
	if displayName == "" {
		displayName = username
	}
	if err := validProfile(displayName, strings.TrimSpace(request.Email)); err != nil {
		return entity.Account{}, err
	}
	if err := s.checkPassword(password, username); err != nil {
		return entity.Account{}, err
	}
	hash, err := s.opts.Hasher.Hash(password)
	if err != nil {
		return entity.Account{}, err
	}
	now := s.now()
	id, err := newUUID()
	if err != nil {
		return entity.Account{}, err
	}
	user := entity.Account{ID: id, Username: username, DisplayName: displayName, Email: strings.TrimSpace(request.Email),
		Status: entity.UserActive, Role: entity.RoleAdmin, AuthVersion: 1, Revision: 1, CreatedBy: "system:bootstrap",
		CreatedAt: now, UpdatedAt: now}
	actor := entity.AuditActor{ID: "system:bootstrap", Type: entity.PrincipalSystem, DisplayName: "Local administrator bootstrap"}
	if err := s.repo.BootstrapAdmin(ctx, user, hash, s.event(ctx, actor, "user.bootstrap_admin", "user", id, entity.AuditAllowed, "", nil)); err != nil {
		return entity.Account{}, unavailable(err)
	}
	return user, nil
}

// RecoverAdmin makes an existing account an active administrator and
// returns a reset secret, for a lockout no administrator can fix. It runs
// only from the trusted local command.
func (s *IdentityService) RecoverAdmin(ctx context.Context, username string) (entity.Account, ports.SetupSecret, error) {
	username = strings.ToLower(strings.TrimSpace(username))
	now := s.now()
	token, secret, err := s.newSetupToken("", entity.SetupPurposeReset, "system:recovery", now)
	if err != nil {
		return entity.Account{}, ports.SetupSecret{}, err
	}
	actor := entity.AuditActor{ID: "system:recovery", Type: entity.PrincipalSystem, DisplayName: "Local administrator recovery"}
	user, err := s.repo.RecoverAdmin(ctx, username, token, s.event(ctx, actor, "user.recover_admin", "user", "", entity.AuditAllowed, "", nil))
	if err != nil {
		return entity.Account{}, ports.SetupSecret{}, unavailable(err)
	}
	return user, ports.SetupSecret{Secret: secret, ExpiresAt: token.ExpiresAt}, nil
}

// ---- Authorization ----

// Authorize returns nil when p holds permission, and otherwise records the
// denial in the security audit (independently of any business
// transaction) and returns entity.ErrPermissionDenied.
func (s *IdentityService) Authorize(ctx context.Context, p entity.Principal, permission entity.Permission, resourceType, resourceID string) error {
	allowed := entity.ValidPermission(permission) && p.Can(permission)
	s.opts.Metrics.AuthorizationDecision(string(permission), allowed)
	if allowed {
		return nil
	}
	actor := entity.ActorOf(p)
	if p.ID == "" {
		actor = entity.AuditActor{ID: "anonymous", Type: entity.PrincipalSystem, DisplayName: "Anonymous"}
	}
	s.appendAudit(ctx, s.event(ctx, actor, string(permission), resourceType, resourceID, entity.AuditDenied, "permission_denied", nil))
	return entity.ErrPermissionDenied
}

// RecordAllowed records a privileged operation that succeeded, for those
// whose business change is stored elsewhere (supervision commands).
func (s *IdentityService) RecordAllowed(ctx context.Context, p entity.Principal, action, resourceType, resourceID string, details map[string]string) {
	s.appendAudit(ctx, s.event(ctx, entity.ActorOf(p), action, resourceType, resourceID, entity.AuditAllowed, "", details))
}

// RecordDenied records an operation refused after the route check (for
// example a supervision command the execution's state made privileged).
func (s *IdentityService) RecordDenied(ctx context.Context, p entity.Principal, action, resourceType, resourceID, reason string) {
	s.opts.Metrics.AuthorizationDecision(action, false)
	s.appendAudit(ctx, s.event(ctx, entity.ActorOf(p), action, resourceType, resourceID, entity.AuditDenied, reason, nil))
}

// AuthorizeInitiator checks, before scheduled work runs, that the person
// responsible for a supervised execution still holds permission. In the
// legacy modes everyone keeps full access. In multi-user mode legacy and
// system initiators hold nothing, so their scheduled work pauses until an
// eligible person takes responsibility. Storage failures return
// entity.ErrAuthUnavailable: the work waits rather than run unchecked.
func (s *IdentityService) AuthorizeInitiator(ctx context.Context, initiator string, permission entity.Permission) error {
	if s.opts.Mode != entity.AuthModeMultiUser {
		return nil
	}
	if !strings.HasPrefix(initiator, entity.UserPrincipalPrefix) {
		return fmt.Errorf("%w: %s holds no authority in multi-user mode", entity.ErrPermissionDenied, cmpOr(initiator, "an unknown initiator"))
	}
	user, err := s.repo.User(ctx, strings.TrimPrefix(initiator, entity.UserPrincipalPrefix))
	if errors.Is(err, entity.ErrUserNotFound) {
		return fmt.Errorf("%w: the initiating account no longer exists", entity.ErrPermissionDenied)
	}
	if err != nil {
		return unavailable(err)
	}
	if user.Status != entity.UserActive {
		return fmt.Errorf("%w: %s's account is %s", entity.ErrPermissionDenied, user.DisplayName, user.Status)
	}
	if !user.Role.Has(permission) {
		return fmt.Errorf("%w: %s's %s role no longer grants %s", entity.ErrPermissionDenied, user.DisplayName, user.Role, permission)
	}
	return nil
}

func cmpOr(value, fallback string) string {
	if value == "" {
		return fallback
	}
	return value
}

// Roles lists the fixed roles.
func Roles() []ports.RoleDefinition {
	roles := make([]ports.RoleDefinition, 0, len(entity.Roles))
	for _, role := range entity.Roles {
		roles = append(roles, ports.RoleDefinition{Role: role, Permissions: role.Permissions()})
	}
	return roles
}

// ---- Audit ----

func (s *IdentityService) event(ctx context.Context, actor entity.AuditActor, action, resourceType, resourceID, outcome, reason string,
	details map[string]string) entity.SecurityAuditEvent {
	id, _ := newUUID()
	return entity.SecurityAuditEvent{ID: id, Actor: actor, Action: action, ResourceType: resourceType, ResourceID: resourceID,
		Outcome: outcome, ReasonCode: reason, RequestID: entity.RequestIDFrom(ctx), Details: details, CreatedAt: s.now()}
}

// appendAudit stores an event on its own; it survives the caller's
// cancellation and rollback.
func (s *IdentityService) appendAudit(ctx context.Context, event entity.SecurityAuditEvent) {
	ctx, cancel := context.WithTimeout(context.WithoutCancel(ctx), 5*time.Second)
	defer cancel()
	if err := s.repo.AppendAudit(ctx, event); err != nil {
		s.opts.Metrics.AuditWriteFailed()
		s.log.Error("could not store security audit event", "action", event.Action, "outcome", event.Outcome, "error", err)
	}
}

func joinPermissions(permissions []entity.Permission) string {
	values := make([]string, len(permissions))
	for i, p := range permissions {
		values[i] = string(p)
	}
	return strings.Join(values, ",")
}

func hasControl(s string) bool {
	return strings.IndexFunc(s, unicode.IsControl) >= 0
}

// sanitizeText drops control characters and bounds the length.
func sanitizeText(s string, limit int) string {
	s = strings.Map(func(r rune) rune {
		if unicode.IsControl(r) {
			return ' '
		}
		return r
	}, strings.TrimSpace(s))
	if utf8.RuneCountInString(s) > limit {
		s = string([]rune(s)[:limit])
	}
	return s
}

// ---- Throttling ----

// attemptLimiter counts failed sign-ins per key within a window, in
// memory; the per-account lock in the database survives restarts.
type attemptLimiter struct {
	mu      sync.Mutex
	entries map[string]*attempts
	window  time.Duration
}

type attempts struct {
	count int
	start time.Time
}

// blocked returns how long to wait when a key reached its limit; keys and
// limits alternate.
func (l *attemptLimiter) blocked(now time.Time, keysAndLimits ...any) time.Duration {
	l.mu.Lock()
	defer l.mu.Unlock()
	var wait time.Duration
	for i := 0; i+1 < len(keysAndLimits); i += 2 {
		key, limit := keysAndLimits[i].(string), keysAndLimits[i+1].(int)
		entry := l.entries[key]
		if entry == nil || now.Sub(entry.start) >= l.window {
			continue
		}
		if entry.count >= limit {
			wait = max(wait, entry.start.Add(l.window).Sub(now))
		}
	}
	return wait
}

func (l *attemptLimiter) fail(now time.Time, keys ...string) {
	l.mu.Lock()
	defer l.mu.Unlock()
	if len(l.entries) > 10000 {
		for key, entry := range l.entries {
			if now.Sub(entry.start) >= l.window {
				delete(l.entries, key)
			}
		}
	}
	for _, key := range keys {
		entry := l.entries[key]
		if entry == nil || now.Sub(entry.start) >= l.window {
			entry = &attempts{start: now}
			l.entries[key] = entry
		}
		entry.count++
	}
}

func (l *attemptLimiter) succeed(key string) {
	l.mu.Lock()
	defer l.mu.Unlock()
	delete(l.entries, key)
}

var _ ports.IdentityService = (*IdentityService)(nil)

// MinPasswordLength implements ports.IdentityService.
func (s *IdentityService) MinPasswordLength() int { return s.opts.MinPasswordLength }

// TokenMaxLifetime implements ports.IdentityService.
func (s *IdentityService) TokenMaxLifetime() time.Duration { return s.opts.TokenMaxLifetime }
