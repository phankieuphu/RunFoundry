package repository

import (
	"context"
	"database/sql"
	"encoding/base64"
	"encoding/json"
	"errors"
	"fmt"
	"regexp"
	"strings"
	"time"

	"runfoundry/internal/domain/entity"
	"runfoundry/internal/domain/ports"
)

// IdentityRepository stores accounts, credentials, sessions, personal
// access tokens, setup secrets and the security audit in PostgreSQL.
type IdentityRepository struct {
	db *sql.DB
}

var _ ports.IdentityRepository = (*IdentityRepository)(nil)

func NewIdentityRepository(db *sql.DB) *IdentityRepository { return &IdentityRepository{db: db} }

// adminLock serializes every change that can affect the set of active
// administrators, so concurrent demotions cannot remove the last one.
const adminLock = `SELECT pg_advisory_xact_lock(hashtext('runfoundry:identity-admins'))`

var uuidPattern = regexp.MustCompile(`^[0-9a-fA-F]{8}-[0-9a-fA-F]{4}-[0-9a-fA-F]{4}-[0-9a-fA-F]{4}-[0-9a-fA-F]{12}$`)

func validUUID(id string) bool { return uuidPattern.MatchString(id) }

type scanner interface{ Scan(...any) error }

const userColumns = `u.id::text, u.username, u.display_name, COALESCE(u.email, ''), u.status, u.role, u.auth_version, u.revision,
    u.created_by, u.created_at, u.updated_at, u.last_login_at, u.disabled_at`

func scanUser(row scanner, extra ...any) (entity.Account, error) {
	var u entity.Account
	var status, role string
	var lastLogin, disabled sql.NullTime
	dest := append([]any{&u.ID, &u.Username, &u.DisplayName, &u.Email, &status, &role, &u.AuthVersion, &u.Revision,
		&u.CreatedBy, &u.CreatedAt, &u.UpdatedAt, &lastLogin, &disabled}, extra...)
	if err := row.Scan(dest...); err != nil {
		return u, err
	}
	u.Status, u.Role = entity.UserStatus(status), entity.UserRole(role)
	u.CreatedAt, u.UpdatedAt = u.CreatedAt.UTC(), u.UpdatedAt.UTC()
	u.LastLoginAt, u.DisabledAt = utc(lastLogin), utc(disabled)
	return u, nil
}

func utc(t sql.NullTime) time.Time {
	if !t.Valid {
		return time.Time{}
	}
	return t.Time.UTC()
}

func nullString(s string) any {
	if s == "" {
		return nil
	}
	return s
}

func insertAudit(ctx context.Context, tx interface {
	ExecContext(context.Context, string, ...any) (sql.Result, error)
}, e entity.SecurityAuditEvent) error {
	if e.ID == "" || !validUUID(e.ID) {
		return fmt.Errorf("%w: audit event needs an id", entity.ErrInvalid)
	}
	snapshot, err := json.Marshal(e.Actor)
	if err != nil {
		return err
	}
	var initiated any
	if e.InitiatedBy != nil {
		if initiated, err = json.Marshal(e.InitiatedBy); err != nil {
			return err
		}
	}
	details, err := json.Marshal(nonNilMap(e.Details))
	if err != nil {
		return err
	}
	created := e.CreatedAt
	if created.IsZero() {
		created = time.Now().UTC()
	}
	_, err = tx.ExecContext(ctx, `
        INSERT INTO security_audit_events (id, actor_id, actor_type, actor_snapshot, initiated_by, action, resource_type, resource_id,
            outcome, reason_code, request_id, details, created_at)
        VALUES ($1::uuid, $2, $3, $4, $5, $6, $7, $8, $9, $10, $11, $12, $13)`,
		e.ID, e.Actor.ID, string(e.Actor.Type), snapshot, initiated, e.Action, e.ResourceType, e.ResourceID, e.Outcome, e.ReasonCode,
		e.RequestID, details, created)
	return err
}

// inTx runs fn in a transaction and commits when it returns nil.
func (r *IdentityRepository) inTx(ctx context.Context, fn func(*sql.Tx) error) error {
	tx, err := r.db.BeginTx(ctx, nil)
	if err != nil {
		return err
	}
	defer tx.Rollback()
	if err := fn(tx); err != nil {
		return err
	}
	return tx.Commit()
}

func revokeCredentials(ctx context.Context, tx *sql.Tx, userID string, at time.Time, keepSession string) error {
	if _, err := tx.ExecContext(ctx, `UPDATE user_sessions SET revoked_at = $2 WHERE user_id = $1::uuid AND revoked_at IS NULL
        AND ($3 = '' OR id::text <> $3)`, userID, at, keepSession); err != nil {
		return err
	}
	_, err := tx.ExecContext(ctx, `UPDATE personal_access_tokens SET revoked_at = $2 WHERE user_id = $1::uuid AND revoked_at IS NULL`, userID, at)
	return err
}

func insertUser(ctx context.Context, tx *sql.Tx, u entity.Account) error {
	_, err := tx.ExecContext(ctx, `
        INSERT INTO users (id, username, display_name, email, status, role, auth_version, revision, created_by, created_at, updated_at)
        VALUES ($1::uuid, $2, $3, $4, $5, $6, $7, $8, $9, $10, $11)`,
		u.ID, u.Username, u.DisplayName, nullString(u.Email), string(u.Status), string(u.Role), u.AuthVersion, u.Revision, u.CreatedBy,
		u.CreatedAt, u.UpdatedAt)
	if isUniqueViolation(err) {
		return entity.ErrUsernameExists
	}
	return err
}

func insertSetupToken(ctx context.Context, tx *sql.Tx, t entity.SetupToken) error {
	// Earlier unconsumed secrets of the same purpose stop working.
	if _, err := tx.ExecContext(ctx, `UPDATE identity_setup_tokens SET consumed_at = $3
        WHERE user_id = $1::uuid AND purpose = $2 AND consumed_at IS NULL`, t.UserID, t.Purpose, t.CreatedAt); err != nil {
		return err
	}
	_, err := tx.ExecContext(ctx, `
        INSERT INTO identity_setup_tokens (id, user_id, purpose, secret_digest, created_by, created_at, expires_at)
        VALUES ($1::uuid, $2::uuid, $3, $4, $5, $6, $7)`, t.ID, t.UserID, t.Purpose, t.Digest, t.CreatedBy, t.CreatedAt, t.ExpiresAt)
	return err
}

// CreateUser implements ports.IdentityRepository.
func (r *IdentityRepository) CreateUser(ctx context.Context, user entity.Account, setup entity.SetupToken, audit entity.SecurityAuditEvent) error {
	setup.UserID = user.ID
	return r.inTx(ctx, func(tx *sql.Tx) error {
		if err := insertUser(ctx, tx, user); err != nil {
			return err
		}
		if err := insertSetupToken(ctx, tx, setup); err != nil {
			return err
		}
		return insertAudit(ctx, tx, audit)
	})
}

// BootstrapAdmin implements ports.IdentityRepository.
func (r *IdentityRepository) BootstrapAdmin(ctx context.Context, user entity.Account, passwordHash string, audit entity.SecurityAuditEvent) error {
	return r.inTx(ctx, func(tx *sql.Tx) error {
		if _, err := tx.ExecContext(ctx, adminLock); err != nil {
			return err
		}
		var exists bool
		if err := tx.QueryRowContext(ctx, `SELECT EXISTS (SELECT 1 FROM users WHERE role = 'admin' AND status = 'active')`).Scan(&exists); err != nil {
			return err
		}
		if exists {
			return entity.ErrBootstrapRefused
		}
		if err := insertUser(ctx, tx, user); err != nil {
			return err
		}
		if _, err := tx.ExecContext(ctx, `INSERT INTO user_credentials (user_id, password_hash, password_changed_at, updated_at)
            VALUES ($1::uuid, $2, $3, $3)`, user.ID, passwordHash, user.CreatedAt); err != nil {
			return err
		}
		return insertAudit(ctx, tx, audit)
	})
}

// RecoverAdmin implements ports.IdentityRepository.
func (r *IdentityRepository) RecoverAdmin(ctx context.Context, username string, reset entity.SetupToken, audit entity.SecurityAuditEvent) (entity.Account, error) {
	var user entity.Account
	err := r.inTx(ctx, func(tx *sql.Tx) error {
		if _, err := tx.ExecContext(ctx, adminLock); err != nil {
			return err
		}
		var id string
		err := tx.QueryRowContext(ctx, `SELECT id::text FROM users WHERE lower(username) = lower($1) FOR UPDATE`, username).Scan(&id)
		if errors.Is(err, sql.ErrNoRows) {
			return entity.ErrUserNotFound
		}
		if err != nil {
			return err
		}
		user, err = scanUser(tx.QueryRowContext(ctx, `
            UPDATE users u SET role = 'admin', status = 'active', disabled_at = NULL, auth_version = auth_version + 1,
                revision = revision + 1, updated_at = $2
            WHERE id = $1::uuid RETURNING `+userColumns, id, reset.CreatedAt))
		if err != nil {
			return err
		}
		if err := revokeCredentials(ctx, tx, id, reset.CreatedAt, ""); err != nil {
			return err
		}
		if _, err := tx.ExecContext(ctx, `UPDATE user_credentials SET failed_attempts = 0, locked_until = NULL WHERE user_id = $1::uuid`, id); err != nil {
			return err
		}
		reset.UserID = id
		if err := insertSetupToken(ctx, tx, reset); err != nil {
			return err
		}
		audit.ResourceID = id
		return insertAudit(ctx, tx, audit)
	})
	return user, err
}

// User implements ports.IdentityRepository.
func (r *IdentityRepository) User(ctx context.Context, id string) (entity.Account, error) {
	if !validUUID(id) {
		return entity.Account{}, entity.ErrUserNotFound
	}
	user, err := scanUser(r.db.QueryRowContext(ctx, `SELECT `+userColumns+` FROM users u WHERE u.id = $1::uuid`, id))
	if errors.Is(err, sql.ErrNoRows) {
		return entity.Account{}, entity.ErrUserNotFound
	}
	return user, err
}

// UserByUsername implements ports.IdentityRepository.
func (r *IdentityRepository) UserByUsername(ctx context.Context, username string) (entity.Account, entity.UserCredential, error) {
	var hash sql.NullString
	var changed, locked sql.NullTime
	var failed sql.NullInt64
	user, err := scanUser(r.db.QueryRowContext(ctx, `SELECT `+userColumns+`, c.password_hash, c.password_changed_at, c.failed_attempts, c.locked_until
        FROM users u LEFT JOIN user_credentials c ON c.user_id = u.id WHERE lower(u.username) = lower($1)`, username),
		&hash, &changed, &failed, &locked)
	if errors.Is(err, sql.ErrNoRows) {
		return entity.Account{}, entity.UserCredential{}, entity.ErrUserNotFound
	}
	if err != nil {
		return entity.Account{}, entity.UserCredential{}, err
	}
	return user, entity.UserCredential{UserID: user.ID, PasswordHash: hash.String, PasswordChangedAt: utc(changed),
		FailedAttempts: int(failed.Int64), LockedUntil: utc(locked)}, nil
}

type userCursor struct {
	Username string `json:"u"`
	ID       string `json:"i"`
}

func encodeCursor(value any) string {
	data, _ := json.Marshal(value)
	return base64.RawURLEncoding.EncodeToString(data)
}

func decodeCursor(cursor string, value any) error {
	data, err := base64.RawURLEncoding.DecodeString(cursor)
	if err != nil || json.Unmarshal(data, value) != nil {
		return fmt.Errorf("%w: invalid cursor", entity.ErrInvalid)
	}
	return nil
}

// Users implements ports.IdentityRepository with keyset pagination on
// (lower(username), id).
func (r *IdentityRepository) Users(ctx context.Context, filter ports.UserFilter) ([]entity.Account, string, error) {
	query := `SELECT ` + userColumns + ` FROM users u WHERE TRUE`
	var args []any
	arg := func(v any) string {
		args = append(args, v)
		return fmt.Sprintf("$%d", len(args))
	}
	if q := strings.TrimSpace(filter.Query); q != "" {
		pattern := "%" + strings.NewReplacer(`\`, `\\`, `%`, `\%`, `_`, `\_`).Replace(strings.ToLower(q)) + "%"
		p := arg(pattern)
		// An exact user ID also matches, so audit links can find the account.
		id := arg(strings.ToLower(q))
		query += ` AND (lower(u.username) LIKE ` + p + ` OR lower(u.display_name) LIKE ` + p + ` OR lower(COALESCE(u.email, '')) LIKE ` + p +
			` OR u.id::text = ` + id + `)`
	}
	if filter.Role != "" {
		query += ` AND u.role = ` + arg(string(filter.Role))
	}
	if filter.Status != "" {
		query += ` AND u.status = ` + arg(string(filter.Status))
	}
	if filter.Cursor != "" {
		var c userCursor
		if err := decodeCursor(filter.Cursor, &c); err != nil {
			return nil, "", err
		}
		query += ` AND (lower(u.username), u.id::text) > (` + arg(c.Username) + `, ` + arg(c.ID) + `)`
	}
	query += fmt.Sprintf(` ORDER BY lower(u.username), u.id::text LIMIT %d`, filter.Limit+1)
	rows, err := r.db.QueryContext(ctx, query, args...)
	if err != nil {
		return nil, "", err
	}
	defer rows.Close()
	users := []entity.Account{}
	for rows.Next() {
		user, err := scanUser(rows)
		if err != nil {
			return nil, "", err
		}
		users = append(users, user)
	}
	if err := rows.Err(); err != nil {
		return nil, "", err
	}
	next := ""
	if len(users) > filter.Limit {
		users = users[:filter.Limit]
		last := users[len(users)-1]
		next = encodeCursor(userCursor{Username: strings.ToLower(last.Username), ID: last.ID})
	}
	return users, next, nil
}

// UpdateUser implements ports.IdentityRepository.
func (r *IdentityRepository) UpdateUser(ctx context.Context, update ports.UserUpdate, audit func(before, after entity.Account) entity.SecurityAuditEvent) (entity.Account, error) {
	if !validUUID(update.ID) {
		return entity.Account{}, entity.ErrUserNotFound
	}
	var updated entity.Account
	err := r.inTx(ctx, func(tx *sql.Tx) error {
		if _, err := tx.ExecContext(ctx, adminLock); err != nil {
			return err
		}
		before, err := scanUser(tx.QueryRowContext(ctx, `SELECT `+userColumns+` FROM users u WHERE u.id = $1::uuid FOR UPDATE`, update.ID))
		if errors.Is(err, sql.ErrNoRows) {
			return entity.ErrUserNotFound
		}
		if err != nil {
			return err
		}
		if before.Revision != update.ExpectedRevision {
			return entity.ErrStaleRevision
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
				return fmt.Errorf("%w: a pending account becomes active when its owner completes setup", entity.ErrInvalid)
			}
			after.Status = *update.Status
		}
		deactivated := before.Status != after.Status && after.Status != entity.UserActive && after.Status != entity.UserPending
		bump := 0
		if before.Status != after.Status {
			bump = 1
		}
		disabledAt := any(nil)
		if after.Status == entity.UserDisabled {
			disabledAt = update.At
			if before.Status == entity.UserDisabled {
				disabledAt = nullTimeValue(before.DisabledAt)
			}
		}
		updated, err = scanUser(tx.QueryRowContext(ctx, `
            UPDATE users u SET display_name = $2, email = $3, role = $4, status = $5, auth_version = auth_version + $6,
                revision = revision + 1, updated_at = $7, disabled_at = $8
            WHERE id = $1::uuid RETURNING `+userColumns,
			update.ID, after.DisplayName, nullString(after.Email), string(after.Role), string(after.Status), bump, update.At, disabledAt))
		if err != nil {
			return err
		}
		if deactivated {
			if err := revokeCredentials(ctx, tx, update.ID, update.At, ""); err != nil {
				return err
			}
		}
		wasAdmin := before.Role == entity.RoleAdmin && before.Status == entity.UserActive
		isAdmin := updated.Role == entity.RoleAdmin && updated.Status == entity.UserActive
		if wasAdmin && !isAdmin {
			var admins int
			if err := tx.QueryRowContext(ctx, `SELECT count(*) FROM users WHERE role = 'admin' AND status = 'active'`).Scan(&admins); err != nil {
				return err
			}
			if admins == 0 {
				return entity.ErrLastAdmin
			}
		}
		return insertAudit(ctx, tx, audit(before, updated))
	})
	return updated, err
}

func nullTimeValue(t time.Time) any {
	if t.IsZero() {
		return nil
	}
	return t
}

// IssueSetupToken implements ports.IdentityRepository.
func (r *IdentityRepository) IssueSetupToken(ctx context.Context, token entity.SetupToken, audit entity.SecurityAuditEvent) error {
	return r.inTx(ctx, func(tx *sql.Tx) error {
		if err := insertSetupToken(ctx, tx, token); err != nil {
			return err
		}
		return insertAudit(ctx, tx, audit)
	})
}

// ConsumeSetupToken implements ports.IdentityRepository. The token row is
// locked, so of concurrent consumers exactly one sees it unconsumed.
func (r *IdentityRepository) ConsumeSetupToken(ctx context.Context, digest []byte, passwordHash string, at time.Time,
	audit func(entity.Account, entity.SetupToken) entity.SecurityAuditEvent) (entity.Account, error) {
	var user entity.Account
	err := r.inTx(ctx, func(tx *sql.Tx) error {
		var token entity.SetupToken
		var consumed sql.NullTime
		err := tx.QueryRowContext(ctx, `SELECT id::text, user_id::text, purpose, created_by, created_at, expires_at, consumed_at
            FROM identity_setup_tokens WHERE secret_digest = $1 FOR UPDATE`, digest).
			Scan(&token.ID, &token.UserID, &token.Purpose, &token.CreatedBy, &token.CreatedAt, &token.ExpiresAt, &consumed)
		if errors.Is(err, sql.ErrNoRows) {
			return entity.ErrSetupTokenInvalid
		}
		if err != nil {
			return err
		}
		if consumed.Valid || !at.Before(token.ExpiresAt) {
			return entity.ErrSetupTokenInvalid
		}
		current, err := scanUser(tx.QueryRowContext(ctx, `SELECT `+userColumns+` FROM users u WHERE u.id = $1::uuid FOR UPDATE`, token.UserID))
		if err != nil {
			return err
		}
		if current.Status == entity.UserDisabled {
			return entity.ErrSetupTokenInvalid
		}
		if _, err := tx.ExecContext(ctx, `UPDATE identity_setup_tokens SET consumed_at = $2 WHERE id = $1::uuid`, token.ID, at); err != nil {
			return err
		}
		if _, err := tx.ExecContext(ctx, `
            INSERT INTO user_credentials (user_id, password_hash, password_changed_at, failed_attempts, locked_until, updated_at)
            VALUES ($1::uuid, $2, $3, 0, NULL, $3)
            ON CONFLICT (user_id) DO UPDATE SET password_hash = excluded.password_hash, password_changed_at = excluded.password_changed_at,
                failed_attempts = 0, locked_until = NULL, updated_at = excluded.updated_at`, token.UserID, passwordHash, at); err != nil {
			return err
		}
		user, err = scanUser(tx.QueryRowContext(ctx, `
            UPDATE users u SET status = CASE WHEN status = 'pending' THEN 'active' ELSE status END,
                auth_version = auth_version + 1, revision = revision + 1, updated_at = $2
            WHERE id = $1::uuid RETURNING `+userColumns, token.UserID, at))
		if err != nil {
			return err
		}
		if err := revokeCredentials(ctx, tx, token.UserID, at, ""); err != nil {
			return err
		}
		return insertAudit(ctx, tx, audit(user, token))
	})
	return user, err
}

// RecordLoginFailure implements ports.IdentityRepository.
func (r *IdentityRepository) RecordLoginFailure(ctx context.Context, userID string, at time.Time, lockUntil func(int) time.Time) error {
	return r.inTx(ctx, func(tx *sql.Tx) error {
		var failures int
		err := tx.QueryRowContext(ctx, `UPDATE user_credentials SET failed_attempts = failed_attempts + 1, updated_at = $2
            WHERE user_id = $1::uuid RETURNING failed_attempts`, userID, at).Scan(&failures)
		if errors.Is(err, sql.ErrNoRows) {
			return nil // no password yet: nothing to lock
		}
		if err != nil {
			return err
		}
		if until := lockUntil(failures); !until.IsZero() {
			_, err = tx.ExecContext(ctx, `UPDATE user_credentials SET locked_until = $2 WHERE user_id = $1::uuid`, userID, until)
		}
		return err
	})
}

const sessionColumns = `s.id::text, s.user_id::text, s.secret_digest, s.auth_version, s.created_at, s.last_seen_at, s.expires_at, s.revoked_at, s.client_summary`

func scanSession(row scanner, extra ...any) (entity.Session, error) {
	var s entity.Session
	var revoked sql.NullTime
	dest := append([]any{&s.ID, &s.UserID, &s.SecretDigest, &s.AuthVersion, &s.CreatedAt, &s.LastSeenAt, &s.ExpiresAt, &revoked, &s.ClientSummary}, extra...)
	if err := row.Scan(dest...); err != nil {
		return s, err
	}
	s.CreatedAt, s.LastSeenAt, s.ExpiresAt, s.RevokedAt = s.CreatedAt.UTC(), s.LastSeenAt.UTC(), s.ExpiresAt.UTC(), utc(revoked)
	return s, nil
}

// CreateSession implements ports.IdentityRepository.
func (r *IdentityRepository) CreateSession(ctx context.Context, s entity.Session, audit entity.SecurityAuditEvent) error {
	return r.inTx(ctx, func(tx *sql.Tx) error {
		if _, err := tx.ExecContext(ctx, `
            INSERT INTO user_sessions (id, user_id, secret_digest, auth_version, created_at, last_seen_at, expires_at, client_summary)
            VALUES ($1::uuid, $2::uuid, $3, $4, $5, $6, $7, $8)`,
			s.ID, s.UserID, s.SecretDigest, s.AuthVersion, s.CreatedAt, s.LastSeenAt, s.ExpiresAt, s.ClientSummary); err != nil {
			return err
		}
		if _, err := tx.ExecContext(ctx, `UPDATE users SET last_login_at = $2 WHERE id = $1::uuid`, s.UserID, s.CreatedAt); err != nil {
			return err
		}
		if _, err := tx.ExecContext(ctx, `UPDATE user_credentials SET failed_attempts = 0, locked_until = NULL WHERE user_id = $1::uuid`, s.UserID); err != nil {
			return err
		}
		return insertAudit(ctx, tx, audit)
	})
}

// SessionByDigest implements ports.IdentityRepository.
func (r *IdentityRepository) SessionByDigest(ctx context.Context, digest []byte) (entity.Session, entity.Account, error) {
	var user entity.Account
	row := r.db.QueryRowContext(ctx, `SELECT `+sessionColumns+`, `+userColumns+`
        FROM user_sessions s JOIN users u ON u.id = s.user_id WHERE s.secret_digest = $1`, digest)
	var status, role string
	var lastLogin, disabled sql.NullTime
	session, err := scanSession(row, &user.ID, &user.Username, &user.DisplayName, &user.Email, &status, &role, &user.AuthVersion,
		&user.Revision, &user.CreatedBy, &user.CreatedAt, &user.UpdatedAt, &lastLogin, &disabled)
	if errors.Is(err, sql.ErrNoRows) {
		return entity.Session{}, entity.Account{}, entity.ErrSessionExpired
	}
	if err != nil {
		return entity.Session{}, entity.Account{}, err
	}
	user.Status, user.Role, user.LastLoginAt, user.DisabledAt = entity.UserStatus(status), entity.UserRole(role), utc(lastLogin), utc(disabled)
	return session, user, nil
}

// TouchSession implements ports.IdentityRepository.
func (r *IdentityRepository) TouchSession(ctx context.Context, id string, at time.Time) error {
	_, err := r.db.ExecContext(ctx, `UPDATE user_sessions SET last_seen_at = GREATEST(last_seen_at, $2) WHERE id = $1::uuid AND revoked_at IS NULL`, id, at)
	return err
}

// RevokeSession implements ports.IdentityRepository.
func (r *IdentityRepository) RevokeSession(ctx context.Context, userID, sessionID string, at time.Time, audit *entity.SecurityAuditEvent) (bool, error) {
	if !validUUID(userID) || !validUUID(sessionID) {
		return false, nil
	}
	var revoked bool
	err := r.inTx(ctx, func(tx *sql.Tx) error {
		result, err := tx.ExecContext(ctx, `UPDATE user_sessions SET revoked_at = $3 WHERE id = $1::uuid AND user_id = $2::uuid AND revoked_at IS NULL`,
			sessionID, userID, at)
		if err != nil {
			return err
		}
		n, _ := result.RowsAffected()
		revoked = n > 0
		if !revoked || audit == nil {
			return nil
		}
		return insertAudit(ctx, tx, *audit)
	})
	return revoked, err
}

// RevokeUserSessions implements ports.IdentityRepository.
func (r *IdentityRepository) RevokeUserSessions(ctx context.Context, userID string, at time.Time, audit entity.SecurityAuditEvent) (int, error) {
	if !validUUID(userID) {
		return 0, entity.ErrUserNotFound
	}
	var count int
	err := r.inTx(ctx, func(tx *sql.Tx) error {
		result, err := tx.ExecContext(ctx, `UPDATE user_sessions SET revoked_at = $2 WHERE user_id = $1::uuid AND revoked_at IS NULL`, userID, at)
		if err != nil {
			return err
		}
		n, _ := result.RowsAffected()
		count = int(n)
		if audit.Details == nil {
			audit.Details = map[string]string{}
		}
		audit.Details["sessions"] = fmt.Sprint(count)
		return insertAudit(ctx, tx, audit)
	})
	return count, err
}

// Sessions implements ports.IdentityRepository.
func (r *IdentityRepository) Sessions(ctx context.Context, userID string, now time.Time) ([]entity.Session, error) {
	rows, err := r.db.QueryContext(ctx, `SELECT `+sessionColumns+` FROM user_sessions s
        WHERE s.user_id = $1::uuid AND s.revoked_at IS NULL AND s.expires_at > $2 ORDER BY s.created_at DESC, s.id`, userID, now)
	if err != nil {
		return nil, err
	}
	defer rows.Close()
	sessions := []entity.Session{}
	for rows.Next() {
		session, err := scanSession(rows)
		if err != nil {
			return nil, err
		}
		sessions = append(sessions, session)
	}
	return sessions, rows.Err()
}

// ChangePassword implements ports.IdentityRepository.
func (r *IdentityRepository) ChangePassword(ctx context.Context, userID, passwordHash, keepSessionID string, at time.Time, audit entity.SecurityAuditEvent) error {
	return r.inTx(ctx, func(tx *sql.Tx) error {
		result, err := tx.ExecContext(ctx, `UPDATE user_credentials SET password_hash = $2, password_changed_at = $3, failed_attempts = 0,
            locked_until = NULL, updated_at = $3 WHERE user_id = $1::uuid`, userID, passwordHash, at)
		if err != nil {
			return err
		}
		if n, _ := result.RowsAffected(); n == 0 {
			return entity.ErrUserNotFound
		}
		var version int64
		if err := tx.QueryRowContext(ctx, `UPDATE users SET auth_version = auth_version + 1, updated_at = $2 WHERE id = $1::uuid
            RETURNING auth_version`, userID, at).Scan(&version); err != nil {
			return err
		}
		if _, err := tx.ExecContext(ctx, `UPDATE user_sessions SET revoked_at = $2 WHERE user_id = $1::uuid AND revoked_at IS NULL
            AND id::text <> $3`, userID, at, keepSessionID); err != nil {
			return err
		}
		if keepSessionID != "" {
			if _, err := tx.ExecContext(ctx, `UPDATE user_sessions SET auth_version = $2 WHERE id::text = $1`, keepSessionID, version); err != nil {
				return err
			}
		}
		return insertAudit(ctx, tx, audit)
	})
}

// Credential implements ports.IdentityRepository.
func (r *IdentityRepository) Credential(ctx context.Context, userID string) (entity.UserCredential, error) {
	c := entity.UserCredential{UserID: userID}
	var locked sql.NullTime
	err := r.db.QueryRowContext(ctx, `SELECT password_hash, password_changed_at, failed_attempts, locked_until FROM user_credentials
        WHERE user_id = $1::uuid`, userID).Scan(&c.PasswordHash, &c.PasswordChangedAt, &c.FailedAttempts, &locked)
	if errors.Is(err, sql.ErrNoRows) {
		return c, entity.ErrUserNotFound
	}
	c.LockedUntil = utc(locked)
	return c, err
}

const tokenColumns = `t.id::text, t.user_id::text, t.name, t.token_prefix, t.token_digest, t.scopes, t.created_at, t.expires_at, t.last_used_at, t.revoked_at`

func scanToken(row scanner, extra ...any) (entity.PersonalAccessToken, error) {
	var t entity.PersonalAccessToken
	var scopes []byte
	var used, revoked sql.NullTime
	dest := append([]any{&t.ID, &t.UserID, &t.Name, &t.Prefix, &t.Digest, &scopes, &t.CreatedAt, &t.ExpiresAt, &used, &revoked}, extra...)
	if err := row.Scan(dest...); err != nil {
		return t, err
	}
	t.CreatedAt, t.ExpiresAt, t.LastUsedAt, t.RevokedAt = t.CreatedAt.UTC(), t.ExpiresAt.UTC(), utc(used), utc(revoked)
	return t, json.Unmarshal(scopes, &t.Scopes)
}

// CreateToken implements ports.IdentityRepository.
func (r *IdentityRepository) CreateToken(ctx context.Context, t entity.PersonalAccessToken, audit entity.SecurityAuditEvent) error {
	scopes, err := json.Marshal(t.Scopes)
	if err != nil {
		return err
	}
	return r.inTx(ctx, func(tx *sql.Tx) error {
		if _, err := tx.ExecContext(ctx, `
            INSERT INTO personal_access_tokens (id, user_id, name, token_digest, token_prefix, scopes, created_at, expires_at)
            VALUES ($1::uuid, $2::uuid, $3, $4, $5, $6, $7, $8)`, t.ID, t.UserID, t.Name, t.Digest, t.Prefix, scopes, t.CreatedAt, t.ExpiresAt); err != nil {
			return err
		}
		return insertAudit(ctx, tx, audit)
	})
}

// TokenByDigest implements ports.IdentityRepository.
func (r *IdentityRepository) TokenByDigest(ctx context.Context, digest []byte) (entity.PersonalAccessToken, entity.Account, error) {
	var user entity.Account
	var status, role string
	var lastLogin, disabled sql.NullTime
	token, err := scanToken(r.db.QueryRowContext(ctx, `SELECT `+tokenColumns+`, `+userColumns+`
        FROM personal_access_tokens t JOIN users u ON u.id = t.user_id WHERE t.token_digest = $1`, digest),
		&user.ID, &user.Username, &user.DisplayName, &user.Email, &status, &role, &user.AuthVersion, &user.Revision, &user.CreatedBy,
		&user.CreatedAt, &user.UpdatedAt, &lastLogin, &disabled)
	if errors.Is(err, sql.ErrNoRows) {
		return entity.PersonalAccessToken{}, entity.Account{}, entity.ErrSessionExpired
	}
	if err != nil {
		return entity.PersonalAccessToken{}, entity.Account{}, err
	}
	user.Status, user.Role, user.LastLoginAt, user.DisabledAt = entity.UserStatus(status), entity.UserRole(role), utc(lastLogin), utc(disabled)
	return token, user, nil
}

// TouchToken implements ports.IdentityRepository.
func (r *IdentityRepository) TouchToken(ctx context.Context, id string, at time.Time) error {
	_, err := r.db.ExecContext(ctx, `UPDATE personal_access_tokens SET last_used_at = GREATEST(COALESCE(last_used_at, $2), $2) WHERE id = $1::uuid`, id, at)
	return err
}

// Tokens implements ports.IdentityRepository.
func (r *IdentityRepository) Tokens(ctx context.Context, userID string, now time.Time) ([]entity.PersonalAccessToken, error) {
	rows, err := r.db.QueryContext(ctx, `SELECT `+tokenColumns+` FROM personal_access_tokens t
        WHERE t.user_id = $1::uuid AND t.revoked_at IS NULL AND t.expires_at > $2 ORDER BY t.created_at DESC, t.id`, userID, now)
	if err != nil {
		return nil, err
	}
	defer rows.Close()
	tokens := []entity.PersonalAccessToken{}
	for rows.Next() {
		token, err := scanToken(rows)
		if err != nil {
			return nil, err
		}
		tokens = append(tokens, token)
	}
	return tokens, rows.Err()
}

// RevokeToken implements ports.IdentityRepository.
func (r *IdentityRepository) RevokeToken(ctx context.Context, userID, tokenID string, at time.Time, audit entity.SecurityAuditEvent) (bool, error) {
	if !validUUID(userID) || !validUUID(tokenID) {
		return false, nil
	}
	var revoked bool
	err := r.inTx(ctx, func(tx *sql.Tx) error {
		result, err := tx.ExecContext(ctx, `UPDATE personal_access_tokens SET revoked_at = $3 WHERE id = $1::uuid AND user_id = $2::uuid
            AND revoked_at IS NULL`, tokenID, userID, at)
		if err != nil {
			return err
		}
		n, _ := result.RowsAffected()
		if revoked = n > 0; !revoked {
			return nil
		}
		return insertAudit(ctx, tx, audit)
	})
	return revoked, err
}

// AppendAudit implements ports.IdentityRepository.
func (r *IdentityRepository) AppendAudit(ctx context.Context, event entity.SecurityAuditEvent) error {
	return insertAudit(ctx, r.db, event)
}

type auditCursor struct {
	CreatedAt time.Time `json:"t"`
	ID        string    `json:"i"`
}

// AuditEvents implements ports.IdentityRepository with keyset pagination
// on (created_at, id), newest first.
func (r *IdentityRepository) AuditEvents(ctx context.Context, filter ports.AuditFilter) ([]entity.SecurityAuditEvent, string, error) {
	query := `SELECT id::text, actor_snapshot, initiated_by, action, resource_type, resource_id, outcome, reason_code, request_id, details, created_at
        FROM security_audit_events WHERE TRUE`
	var args []any
	arg := func(v any) string {
		args = append(args, v)
		return fmt.Sprintf("$%d", len(args))
	}
	for column, value := range map[string]string{"actor_id": filter.ActorID, "action": filter.Action, "resource_type": filter.ResourceType,
		"resource_id": filter.ResourceID, "outcome": filter.Outcome} {
		if value != "" {
			query += ` AND ` + column + ` = ` + arg(value)
		}
	}
	if !filter.Since.IsZero() {
		query += ` AND created_at >= ` + arg(filter.Since)
	}
	if !filter.Until.IsZero() {
		query += ` AND created_at < ` + arg(filter.Until)
	}
	if filter.Cursor != "" {
		var c auditCursor
		if err := decodeCursor(filter.Cursor, &c); err != nil || !validUUID(c.ID) {
			return nil, "", fmt.Errorf("%w: invalid cursor", entity.ErrInvalid)
		}
		query += ` AND (created_at, id) < (` + arg(c.CreatedAt) + `, ` + arg(c.ID) + `::uuid)`
	}
	query += fmt.Sprintf(` ORDER BY created_at DESC, id DESC LIMIT %d`, filter.Limit+1)
	rows, err := r.db.QueryContext(ctx, query, args...)
	if err != nil {
		return nil, "", err
	}
	defer rows.Close()
	events := []entity.SecurityAuditEvent{}
	for rows.Next() {
		var e entity.SecurityAuditEvent
		var actor, details []byte
		var initiated []byte
		if err := rows.Scan(&e.ID, &actor, &initiated, &e.Action, &e.ResourceType, &e.ResourceID, &e.Outcome, &e.ReasonCode, &e.RequestID,
			&details, &e.CreatedAt); err != nil {
			return nil, "", err
		}
		e.CreatedAt = e.CreatedAt.UTC()
		if err := json.Unmarshal(actor, &e.Actor); err != nil {
			return nil, "", err
		}
		if len(initiated) > 0 {
			e.InitiatedBy = &entity.AuditActor{}
			if err := json.Unmarshal(initiated, e.InitiatedBy); err != nil {
				return nil, "", err
			}
		}
		if err := json.Unmarshal(details, &e.Details); err != nil {
			return nil, "", err
		}
		events = append(events, e)
	}
	if err := rows.Err(); err != nil {
		return nil, "", err
	}
	next := ""
	if len(events) > filter.Limit {
		events = events[:filter.Limit]
		last := events[len(events)-1]
		next = encodeCursor(auditCursor{CreatedAt: last.CreatedAt, ID: last.ID})
	}
	return events, next, nil
}
