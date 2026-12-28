// Package memory holds in-memory repositories with the same semantics as
// the PostgreSQL ones, for tests.
package memory

import (
	"bytes"
	"context"
	"encoding/base64"
	"errors"
	"fmt"
	"slices"
	"sort"
	"strings"
	"sync"
	"time"

	"runfoundry/internal/domain/entity"
	"runfoundry/internal/domain/ports"
)

// Identity implements ports.IdentityRepository in memory. One mutex
// serializes everything, as the advisory lock and row locks do in
// PostgreSQL. Fail, when set, makes every call fail (storage outage).
type Identity struct {
	mu          sync.Mutex
	users       map[string]entity.Account
	credentials map[string]entity.UserCredential
	sessions    map[string]entity.Session
	tokens      map[string]entity.PersonalAccessToken
	setups      map[string]entity.SetupToken
	audit       []entity.SecurityAuditEvent
	Fail        error
}

var _ ports.IdentityRepository = (*Identity)(nil)

// NewIdentity returns an empty repository.
func NewIdentity() *Identity {
	return &Identity{users: map[string]entity.Account{}, credentials: map[string]entity.UserCredential{},
		sessions: map[string]entity.Session{}, tokens: map[string]entity.PersonalAccessToken{}, setups: map[string]entity.SetupToken{}}
}

// Audit returns the stored audit events, oldest first.
func (m *Identity) Audit() []entity.SecurityAuditEvent {
	m.mu.Lock()
	defer m.mu.Unlock()
	return slices.Clone(m.audit)
}

// SetSessionLastSeen moves a session's last use (to test idle expiry).
func (m *Identity) SetSessionLastSeen(id string, at time.Time) {
	m.mu.Lock()
	defer m.mu.Unlock()
	s := m.sessions[id]
	s.LastSeenAt = at
	m.sessions[id] = s
}

func (m *Identity) lock() (func(), error) {
	m.mu.Lock()
	if m.Fail != nil {
		m.mu.Unlock()
		return nil, m.Fail
	}
	return m.mu.Unlock, nil
}

func (m *Identity) usernameTaken(username string) bool {
	for _, u := range m.users {
		if strings.EqualFold(u.Username, username) {
			return true
		}
	}
	return false
}

func (m *Identity) activeAdmins() int {
	n := 0
	for _, u := range m.users {
		if u.Role == entity.RoleAdmin && u.Status == entity.UserActive {
			n++
		}
	}
	return n
}

func (m *Identity) revoke(userID string, at time.Time, keepSession string) {
	for id, s := range m.sessions {
		if s.UserID == userID && s.RevokedAt.IsZero() && id != keepSession {
			s.RevokedAt = at
			m.sessions[id] = s
		}
	}
	for id, t := range m.tokens {
		if t.UserID == userID && t.RevokedAt.IsZero() {
			t.RevokedAt = at
			m.tokens[id] = t
		}
	}
}

func (m *Identity) addSetup(t entity.SetupToken) {
	for id, old := range m.setups {
		if old.UserID == t.UserID && old.Purpose == t.Purpose && old.ConsumedAt.IsZero() {
			old.ConsumedAt = t.CreatedAt
			m.setups[id] = old
		}
	}
	m.setups[t.ID] = t
}

// CreateUser implements ports.IdentityRepository.
func (m *Identity) CreateUser(_ context.Context, user entity.Account, setup entity.SetupToken, audit entity.SecurityAuditEvent) error {
	unlock, err := m.lock()
	if err != nil {
		return err
	}
	defer unlock()
	if m.usernameTaken(user.Username) {
		return entity.ErrUsernameExists
	}
	m.users[user.ID] = user
	setup.UserID = user.ID
	m.addSetup(setup)
	m.audit = append(m.audit, audit)
	return nil
}

// BootstrapAdmin implements ports.IdentityRepository.
func (m *Identity) BootstrapAdmin(_ context.Context, user entity.Account, hash string, audit entity.SecurityAuditEvent) error {
	unlock, err := m.lock()
	if err != nil {
		return err
	}
	defer unlock()
	if m.activeAdmins() > 0 {
		return entity.ErrBootstrapRefused
	}
	if m.usernameTaken(user.Username) {
		return entity.ErrUsernameExists
	}
	m.users[user.ID] = user
	m.credentials[user.ID] = entity.UserCredential{UserID: user.ID, PasswordHash: hash, PasswordChangedAt: user.CreatedAt}
	m.audit = append(m.audit, audit)
	return nil
}

// RecoverAdmin implements ports.IdentityRepository.
func (m *Identity) RecoverAdmin(_ context.Context, username string, reset entity.SetupToken, audit entity.SecurityAuditEvent) (entity.Account, error) {
	unlock, err := m.lock()
	if err != nil {
		return entity.Account{}, err
	}
	defer unlock()
	for id, u := range m.users {
		if strings.EqualFold(u.Username, username) {
			u.Role, u.Status, u.DisabledAt = entity.RoleAdmin, entity.UserActive, time.Time{}
			u.AuthVersion++
			u.Revision++
			m.users[id] = u
			m.revoke(id, reset.CreatedAt, "")
			c := m.credentials[id]
			c.FailedAttempts, c.LockedUntil = 0, time.Time{}
			if c.UserID != "" {
				m.credentials[id] = c
			}
			reset.UserID = id
			m.addSetup(reset)
			audit.ResourceID = id
			m.audit = append(m.audit, audit)
			return u, nil
		}
	}
	return entity.Account{}, entity.ErrUserNotFound
}

// User implements ports.IdentityRepository.
func (m *Identity) User(_ context.Context, id string) (entity.Account, error) {
	unlock, err := m.lock()
	if err != nil {
		return entity.Account{}, err
	}
	defer unlock()
	u, ok := m.users[id]
	if !ok {
		return entity.Account{}, entity.ErrUserNotFound
	}
	return u, nil
}

// UserByUsername implements ports.IdentityRepository.
func (m *Identity) UserByUsername(_ context.Context, username string) (entity.Account, entity.UserCredential, error) {
	unlock, err := m.lock()
	if err != nil {
		return entity.Account{}, entity.UserCredential{}, err
	}
	defer unlock()
	for id, u := range m.users {
		if strings.EqualFold(u.Username, username) {
			c := m.credentials[id]
			c.UserID = id
			return u, c, nil
		}
	}
	return entity.Account{}, entity.UserCredential{}, entity.ErrUserNotFound
}

// Users implements ports.IdentityRepository.
func (m *Identity) Users(_ context.Context, filter ports.UserFilter) ([]entity.Account, string, error) {
	unlock, err := m.lock()
	if err != nil {
		return nil, "", err
	}
	defer unlock()
	var after string
	if filter.Cursor != "" {
		raw, err := base64.RawURLEncoding.DecodeString(filter.Cursor)
		if err != nil {
			return nil, "", fmt.Errorf("%w: invalid cursor", entity.ErrInvalid)
		}
		after = string(raw)
	}
	users := []entity.Account{}
	q := strings.ToLower(filter.Query)
	for _, u := range m.users {
		key := strings.ToLower(u.Username) + "\x00" + u.ID
		if (q != "" && !strings.Contains(strings.ToLower(u.Username+" "+u.DisplayName+" "+u.Email), q) && strings.ToLower(u.ID) != q) ||
			(filter.Role != "" && u.Role != filter.Role) || (filter.Status != "" && u.Status != filter.Status) || (after != "" && key <= after) {
			continue
		}
		users = append(users, u)
	}
	sort.Slice(users, func(i, j int) bool {
		return strings.ToLower(users[i].Username)+"\x00"+users[i].ID < strings.ToLower(users[j].Username)+"\x00"+users[j].ID
	})
	next := ""
	if len(users) > filter.Limit {
		users = users[:filter.Limit]
		last := users[len(users)-1]
		next = base64.RawURLEncoding.EncodeToString([]byte(strings.ToLower(last.Username) + "\x00" + last.ID))
	}
	return users, next, nil
}

// UpdateUser implements ports.IdentityRepository.
func (m *Identity) UpdateUser(_ context.Context, update ports.UserUpdate, audit func(before, after entity.Account) entity.SecurityAuditEvent) (entity.Account, error) {
	unlock, err := m.lock()
	if err != nil {
		return entity.Account{}, err
	}
	defer unlock()
	before, ok := m.users[update.ID]
	if !ok {
		return entity.Account{}, entity.ErrUserNotFound
	}
	if before.Revision != update.ExpectedRevision {
		return entity.Account{}, entity.ErrStaleRevision
	}
	after := before
	if update.DisplayName != nil {
		after.DisplayName = *update.DisplayName
	}
	if update.Email != nil {
		after.Email = *update.Email
	}
	if update.Role != nil {
		after.Role = *update.Role
	}
	if update.Status != nil {
		if before.Status == entity.UserPending && *update.Status == entity.UserActive {
			return entity.Account{}, fmt.Errorf("%w: a pending account becomes active when its owner completes setup", entity.ErrInvalid)
		}
		after.Status = *update.Status
	}
	if before.Status != after.Status {
		after.AuthVersion++
	}
	if after.Status == entity.UserDisabled && before.Status != entity.UserDisabled {
		after.DisabledAt = update.At
	} else if after.Status != entity.UserDisabled {
		after.DisabledAt = time.Time{}
	}
	after.Revision++
	after.UpdatedAt = update.At
	wasAdmin := before.Role == entity.RoleAdmin && before.Status == entity.UserActive
	isAdmin := after.Role == entity.RoleAdmin && after.Status == entity.UserActive
	m.users[update.ID] = after
	if wasAdmin && !isAdmin && m.activeAdmins() == 0 {
		m.users[update.ID] = before
		return entity.Account{}, entity.ErrLastAdmin
	}
	if before.Status != after.Status && after.Status != entity.UserActive && after.Status != entity.UserPending {
		m.revoke(update.ID, update.At, "")
	}
	m.audit = append(m.audit, audit(before, after))
	return after, nil
}

// IssueSetupToken implements ports.IdentityRepository.
func (m *Identity) IssueSetupToken(_ context.Context, token entity.SetupToken, audit entity.SecurityAuditEvent) error {
	unlock, err := m.lock()
	if err != nil {
		return err
	}
	defer unlock()
	m.addSetup(token)
	m.audit = append(m.audit, audit)
	return nil
}

// ConsumeSetupToken implements ports.IdentityRepository.
func (m *Identity) ConsumeSetupToken(_ context.Context, digest []byte, hash string, at time.Time,
	audit func(entity.Account, entity.SetupToken) entity.SecurityAuditEvent) (entity.Account, error) {
	unlock, err := m.lock()
	if err != nil {
		return entity.Account{}, err
	}
	defer unlock()
	for id, t := range m.setups {
		if !bytes.Equal(t.Digest, digest) {
			continue
		}
		u := m.users[t.UserID]
		if !t.ConsumedAt.IsZero() || !at.Before(t.ExpiresAt) || u.Status == entity.UserDisabled {
			return entity.Account{}, entity.ErrSetupTokenInvalid
		}
		t.ConsumedAt = at
		m.setups[id] = t
		m.credentials[u.ID] = entity.UserCredential{UserID: u.ID, PasswordHash: hash, PasswordChangedAt: at}
		if u.Status == entity.UserPending {
			u.Status = entity.UserActive
		}
		u.AuthVersion++
		u.Revision++
		u.UpdatedAt = at
		m.users[u.ID] = u
		m.revoke(u.ID, at, "")
		m.audit = append(m.audit, audit(u, t))
		return u, nil
	}
	return entity.Account{}, entity.ErrSetupTokenInvalid
}

// RecordLoginFailure implements ports.IdentityRepository.
func (m *Identity) RecordLoginFailure(_ context.Context, userID string, at time.Time, lockUntil func(int) time.Time) error {
	unlock, err := m.lock()
	if err != nil {
		return err
	}
	defer unlock()
	c, ok := m.credentials[userID]
	if !ok {
		return nil
	}
	c.FailedAttempts++
	if until := lockUntil(c.FailedAttempts); !until.IsZero() {
		c.LockedUntil = until
	}
	m.credentials[userID] = c
	return nil
}

// CreateSession implements ports.IdentityRepository.
func (m *Identity) CreateSession(_ context.Context, s entity.Session, audit entity.SecurityAuditEvent) error {
	unlock, err := m.lock()
	if err != nil {
		return err
	}
	defer unlock()
	m.sessions[s.ID] = s
	u := m.users[s.UserID]
	u.LastLoginAt = s.CreatedAt
	m.users[s.UserID] = u
	c := m.credentials[s.UserID]
	c.FailedAttempts, c.LockedUntil = 0, time.Time{}
	m.credentials[s.UserID] = c
	m.audit = append(m.audit, audit)
	return nil
}

// SessionByDigest implements ports.IdentityRepository.
func (m *Identity) SessionByDigest(_ context.Context, digest []byte) (entity.Session, entity.Account, error) {
	unlock, err := m.lock()
	if err != nil {
		return entity.Session{}, entity.Account{}, err
	}
	defer unlock()
	for _, s := range m.sessions {
		if bytes.Equal(s.SecretDigest, digest) {
			return s, m.users[s.UserID], nil
		}
	}
	return entity.Session{}, entity.Account{}, entity.ErrSessionExpired
}

// TouchSession implements ports.IdentityRepository.
func (m *Identity) TouchSession(_ context.Context, id string, at time.Time) error {
	unlock, err := m.lock()
	if err != nil {
		return err
	}
	defer unlock()
	if s, ok := m.sessions[id]; ok && at.After(s.LastSeenAt) {
		s.LastSeenAt = at
		m.sessions[id] = s
	}
	return nil
}

// RevokeSession implements ports.IdentityRepository.
func (m *Identity) RevokeSession(_ context.Context, userID, sessionID string, at time.Time, audit *entity.SecurityAuditEvent) (bool, error) {
	unlock, err := m.lock()
	if err != nil {
		return false, err
	}
	defer unlock()
	s, ok := m.sessions[sessionID]
	if !ok || s.UserID != userID || !s.RevokedAt.IsZero() {
		return false, nil
	}
	s.RevokedAt = at
	m.sessions[sessionID] = s
	if audit != nil {
		m.audit = append(m.audit, *audit)
	}
	return true, nil
}

// RevokeUserSessions implements ports.IdentityRepository.
func (m *Identity) RevokeUserSessions(_ context.Context, userID string, at time.Time, audit entity.SecurityAuditEvent) (int, error) {
	unlock, err := m.lock()
	if err != nil {
		return 0, err
	}
	defer unlock()
	n := 0
	for id, s := range m.sessions {
		if s.UserID == userID && s.RevokedAt.IsZero() {
			s.RevokedAt = at
			m.sessions[id] = s
			n++
		}
	}
	m.audit = append(m.audit, audit)
	return n, nil
}

// Sessions implements ports.IdentityRepository.
func (m *Identity) Sessions(_ context.Context, userID string, now time.Time) ([]entity.Session, error) {
	unlock, err := m.lock()
	if err != nil {
		return nil, err
	}
	defer unlock()
	sessions := []entity.Session{}
	for _, s := range m.sessions {
		if s.UserID == userID && s.RevokedAt.IsZero() && s.ExpiresAt.After(now) {
			sessions = append(sessions, s)
		}
	}
	sort.Slice(sessions, func(i, j int) bool { return sessions[i].CreatedAt.After(sessions[j].CreatedAt) })
	return sessions, nil
}

// ChangePassword implements ports.IdentityRepository.
func (m *Identity) ChangePassword(_ context.Context, userID, hash, keep string, at time.Time, audit entity.SecurityAuditEvent) error {
	unlock, err := m.lock()
	if err != nil {
		return err
	}
	defer unlock()
	c, ok := m.credentials[userID]
	if !ok {
		return entity.ErrUserNotFound
	}
	c.PasswordHash, c.PasswordChangedAt, c.FailedAttempts, c.LockedUntil = hash, at, 0, time.Time{}
	m.credentials[userID] = c
	u := m.users[userID]
	u.AuthVersion++
	m.users[userID] = u
	for id, s := range m.sessions {
		if s.UserID != userID || !s.RevokedAt.IsZero() {
			continue
		}
		if id == keep {
			s.AuthVersion = u.AuthVersion
		} else {
			s.RevokedAt = at
		}
		m.sessions[id] = s
	}
	m.audit = append(m.audit, audit)
	return nil
}

// Credential implements ports.IdentityRepository.
func (m *Identity) Credential(_ context.Context, userID string) (entity.UserCredential, error) {
	unlock, err := m.lock()
	if err != nil {
		return entity.UserCredential{}, err
	}
	defer unlock()
	c, ok := m.credentials[userID]
	if !ok {
		return entity.UserCredential{}, entity.ErrUserNotFound
	}
	return c, nil
}

// CreateToken implements ports.IdentityRepository.
func (m *Identity) CreateToken(_ context.Context, t entity.PersonalAccessToken, audit entity.SecurityAuditEvent) error {
	unlock, err := m.lock()
	if err != nil {
		return err
	}
	defer unlock()
	m.tokens[t.ID] = t
	m.audit = append(m.audit, audit)
	return nil
}

// TokenByDigest implements ports.IdentityRepository.
func (m *Identity) TokenByDigest(_ context.Context, digest []byte) (entity.PersonalAccessToken, entity.Account, error) {
	unlock, err := m.lock()
	if err != nil {
		return entity.PersonalAccessToken{}, entity.Account{}, err
	}
	defer unlock()
	for _, t := range m.tokens {
		if bytes.Equal(t.Digest, digest) {
			return t, m.users[t.UserID], nil
		}
	}
	return entity.PersonalAccessToken{}, entity.Account{}, entity.ErrSessionExpired
}

// TouchToken implements ports.IdentityRepository.
func (m *Identity) TouchToken(_ context.Context, id string, at time.Time) error {
	unlock, err := m.lock()
	if err != nil {
		return err
	}
	defer unlock()
	if t, ok := m.tokens[id]; ok {
		t.LastUsedAt = at
		m.tokens[id] = t
	}
	return nil
}

// Tokens implements ports.IdentityRepository.
func (m *Identity) Tokens(_ context.Context, userID string, now time.Time) ([]entity.PersonalAccessToken, error) {
	unlock, err := m.lock()
	if err != nil {
		return nil, err
	}
	defer unlock()
	tokens := []entity.PersonalAccessToken{}
	for _, t := range m.tokens {
		if t.UserID == userID && t.RevokedAt.IsZero() && t.ExpiresAt.After(now) {
			tokens = append(tokens, t)
		}
	}
	return tokens, nil
}

// RevokeToken implements ports.IdentityRepository.
func (m *Identity) RevokeToken(_ context.Context, userID, tokenID string, at time.Time, audit entity.SecurityAuditEvent) (bool, error) {
	unlock, err := m.lock()
	if err != nil {
		return false, err
	}
	defer unlock()
	t, ok := m.tokens[tokenID]
	if !ok || t.UserID != userID || !t.RevokedAt.IsZero() {
		return false, nil
	}
	t.RevokedAt = at
	m.tokens[tokenID] = t
	m.audit = append(m.audit, audit)
	return true, nil
}

// AppendAudit implements ports.IdentityRepository.
func (m *Identity) AppendAudit(_ context.Context, event entity.SecurityAuditEvent) error {
	unlock, err := m.lock()
	if err != nil {
		return err
	}
	defer unlock()
	m.audit = append(m.audit, event)
	return nil
}

// AuditEvents implements ports.IdentityRepository (newest first, no
// cursor support beyond the first page).
func (m *Identity) AuditEvents(_ context.Context, filter ports.AuditFilter) ([]entity.SecurityAuditEvent, string, error) {
	unlock, err := m.lock()
	if err != nil {
		return nil, "", err
	}
	defer unlock()
	if filter.Cursor != "" {
		return nil, "", errors.New("memory audit: cursors are not supported")
	}
	events := []entity.SecurityAuditEvent{}
	for i := len(m.audit) - 1; i >= 0; i-- {
		e := m.audit[i]
		if (filter.ActorID != "" && e.Actor.ID != filter.ActorID) || (filter.Action != "" && e.Action != filter.Action) ||
			(filter.Outcome != "" && e.Outcome != filter.Outcome) || (filter.ResourceType != "" && e.ResourceType != filter.ResourceType) ||
			(filter.ResourceID != "" && e.ResourceID != filter.ResourceID) {
			continue
		}
		events = append(events, e)
		if len(events) == filter.Limit {
			break
		}
	}
	return events, "", nil
}
