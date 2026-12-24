package repository

import (
	"context"
	"database/sql"
	"errors"
	"fmt"

	"runfoundry/internal/domain/entity"
	"runfoundry/internal/domain/ports"
)

// SupervisionRepository stores sessions in run_supervisions, whose run_id
// primary key allows one session per run.
type SupervisionRepository struct {
	db *sql.DB
}

func NewSupervisionRepository(db *sql.DB) ports.SupervisionRepository {
	return &SupervisionRepository{db: db}
}

const supervisionColumns = `run_id, session_id::text, requested_by, status, COALESCE(error_code, ''),
    created_at, updated_at, started_at, completed_at, revision`

func scanSupervision(row interface{ Scan(...any) error }) (entity.Supervision, error) {
	var s entity.Supervision
	var status string
	var started, completed sql.NullTime
	err := row.Scan(&s.RunID, &s.SessionID, &s.RequestedBy, &status, &s.ErrorCode,
		&s.CreatedAt, &s.UpdatedAt, &started, &completed, &s.Revision)
	s.Status = entity.SupervisionStatus(status)
	s.CreatedAt, s.UpdatedAt = s.CreatedAt.UTC(), s.UpdatedAt.UTC()
	if started.Valid {
		s.StartedAt = started.Time.UTC()
	}
	if completed.Valid {
		s.CompletedAt = completed.Time.UTC()
	}
	return s, err
}

// Get implements ports.SupervisionRepository.
func (r *SupervisionRepository) Get(ctx context.Context, runID string) (entity.Supervision, bool, error) {
	s, err := scanSupervision(r.db.QueryRowContext(ctx, `SELECT `+supervisionColumns+` FROM run_supervisions WHERE run_id = $1`, runID))
	if errors.Is(err, sql.ErrNoRows) {
		return entity.Supervision{}, false, nil
	}
	return s, err == nil, err
}

// CreateIfAbsent implements ports.SupervisionRepository. The run_id primary
// key with ON CONFLICT DO NOTHING means concurrent callers, in any process,
// create one session; the others read the winner's row.
func (r *SupervisionRepository) CreateIfAbsent(ctx context.Context, s entity.Supervision) (entity.Supervision, bool, error) {
	if !s.Status.Stored() {
		return entity.Supervision{}, false, fmt.Errorf("%w: supervision status %q", entity.ErrInvalid, s.Status)
	}
	created, err := scanSupervision(r.db.QueryRowContext(ctx, `
        INSERT INTO run_supervisions (run_id, session_id, requested_by, status, error_code, revision)
        VALUES ($1, $2::uuid, $3, $4, NULLIF($5, ''), 1)
        ON CONFLICT (run_id) DO NOTHING
        RETURNING `+supervisionColumns, s.RunID, s.SessionID, s.RequestedBy, string(s.Status), s.ErrorCode))
	if err == nil {
		return created, true, nil
	}
	if !errors.Is(err, sql.ErrNoRows) {
		return entity.Supervision{}, false, err
	}
	existing, found, err := r.Get(ctx, s.RunID)
	if err == nil && !found {
		return entity.Supervision{}, false, errors.New("supervision conflicted but could not be read")
	}
	return existing, false, err
}

// Transition implements ports.SupervisionRepository as one conditional
// update, so concurrent transitions cannot both succeed.
func (r *SupervisionRepository) Transition(ctx context.Context, runID string, expectedRevision int64, status entity.SupervisionStatus, errorCode string) (entity.Supervision, error) {
	if !status.Stored() {
		return entity.Supervision{}, fmt.Errorf("%w: supervision status %q", entity.ErrInvalid, status)
	}
	s, err := scanSupervision(r.db.QueryRowContext(ctx, `
        UPDATE run_supervisions SET
            status = $3,
            error_code = NULLIF($4, ''),
            revision = revision + 1,
            updated_at = NOW(),
            started_at = CASE WHEN $3 IN ('active', 'waiting_for_user', 'completed') THEN COALESCE(started_at, NOW()) ELSE started_at END,
            completed_at = CASE WHEN $3 = 'completed' THEN NOW() ELSE NULL END
        WHERE run_id = $1 AND revision = $2
        RETURNING `+supervisionColumns, runID, expectedRevision, string(status), errorCode))
	if errors.Is(err, sql.ErrNoRows) {
		return entity.Supervision{}, entity.ErrStaleRevision
	}
	return s, err
}

// ListOpen implements ports.SupervisionRepository using the recovery index.
func (r *SupervisionRepository) ListOpen(ctx context.Context) ([]entity.Supervision, error) {
	rows, err := r.db.QueryContext(ctx, `SELECT `+supervisionColumns+` FROM run_supervisions
        WHERE status IN ('starting', 'active', 'waiting_for_user') ORDER BY updated_at`)
	if err != nil {
		return nil, err
	}
	defer rows.Close()
	var open []entity.Supervision
	for rows.Next() {
		s, err := scanSupervision(rows)
		if err != nil {
			return nil, err
		}
		open = append(open, s)
	}
	return open, rows.Err()
}
