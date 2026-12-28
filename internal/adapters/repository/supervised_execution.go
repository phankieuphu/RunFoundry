package repository

import (
	"context"
	"crypto/rand"
	"database/sql"
	"encoding/json"
	"errors"
	"fmt"
	"time"

	"github.com/jackc/pgx/v5/pgconn"

	"runfoundry/internal/domain/entity"
	"runfoundry/internal/domain/ports"
)

// SupervisedExecutionRepository stores supervise mode in
// supervision_configs, workflow_execution_states, supervision_jobs,
// supervisor_decisions, supervision_operations and supervision_commands.
type SupervisedExecutionRepository struct {
	db *sql.DB
}

func NewSupervisedExecutionRepository(db *sql.DB) ports.SupervisedExecutionRepository {
	return &SupervisedExecutionRepository{db: db}
}

const configColumns = `id::text, COALESCE(chat_id, ''), COALESCE(run_id, ''), revision, config, created_by, created_at`

func scanConfig(row interface{ Scan(...any) error }) (entity.StoredSupervisionConfig, error) {
	var c entity.StoredSupervisionConfig
	var data []byte
	if err := row.Scan(&c.ID, &c.ChatID, &c.RunID, &c.Revision, &data, &c.CreatedBy, &c.CreatedAt); err != nil {
		return c, err
	}
	c.CreatedAt = c.CreatedAt.UTC()
	return c, json.Unmarshal(data, &c.Config)
}

func isUniqueViolation(err error) bool {
	var pgErr *pgconn.PgError
	return errors.As(err, &pgErr) && pgErr.Code == "23505"
}

// SaveChatConfig implements ports.SupervisedExecutionRepository. The
// unique (chat_id, revision) index makes concurrent saves based on the same
// revision fail with a stale revision, whichever process they come from.
func (r *SupervisedExecutionRepository) SaveChatConfig(ctx context.Context, chatID string, config entity.SupervisionConfig, createdBy string, expectedRevision int64) (entity.StoredSupervisionConfig, error) {
	data, err := json.Marshal(config)
	if err != nil {
		return entity.StoredSupervisionConfig{}, err
	}
	tx, err := r.db.BeginTx(ctx, nil)
	if err != nil {
		return entity.StoredSupervisionConfig{}, err
	}
	defer tx.Rollback()
	var current int64
	if err := tx.QueryRowContext(ctx, `SELECT COALESCE(MAX(revision), 0) FROM supervision_configs WHERE chat_id = $1`, chatID).Scan(&current); err != nil {
		return entity.StoredSupervisionConfig{}, err
	}
	if current != expectedRevision {
		return entity.StoredSupervisionConfig{}, entity.ErrStaleRevision
	}
	id, err := newID()
	if err != nil {
		return entity.StoredSupervisionConfig{}, err
	}
	stored, err := scanConfig(tx.QueryRowContext(ctx, `
        INSERT INTO supervision_configs (id, chat_id, revision, schema_version, enabled, config, created_by)
        VALUES ($1::uuid, $2, $3, $4, $5, $6, $7)
        RETURNING `+configColumns, id, chatID, current+1, config.SchemaVersion, config.Enabled, data, createdBy))
	if isUniqueViolation(err) {
		return entity.StoredSupervisionConfig{}, entity.ErrStaleRevision
	}
	if err != nil {
		return entity.StoredSupervisionConfig{}, err
	}
	return stored, tx.Commit()
}

// CreateChatWithConfig implements ports.SupervisedExecutionRepository:
// the chat and the first revision of its policy are inserted in one
// transaction, so neither exists without the other.
func (r *SupervisedExecutionRepository) CreateChatWithConfig(ctx context.Context, chat entity.Chat, config entity.SupervisionConfig, createdBy string) (entity.StoredSupervisionConfig, error) {
	chatJSON, err := chatData(chat)
	if err != nil {
		return entity.StoredSupervisionConfig{}, err
	}
	data, err := json.Marshal(config)
	if err != nil {
		return entity.StoredSupervisionConfig{}, err
	}
	id, err := newID()
	if err != nil {
		return entity.StoredSupervisionConfig{}, err
	}
	tx, err := r.db.BeginTx(ctx, nil)
	if err != nil {
		return entity.StoredSupervisionConfig{}, err
	}
	defer tx.Rollback()
	if _, err := tx.ExecContext(ctx, `INSERT INTO chats (id, provider, title, created, updated, data) VALUES ($1, $2, $3, $4, $5, $6)`,
		chat.ID, chat.Provider, chat.Title, chat.Created, chat.Updated, chatJSON); err != nil {
		if isUniqueViolation(err) {
			return entity.StoredSupervisionConfig{}, fmt.Errorf("%w: chat %s already exists", entity.ErrInvalid, chat.ID)
		}
		return entity.StoredSupervisionConfig{}, err
	}
	stored, err := scanConfig(tx.QueryRowContext(ctx, `
        INSERT INTO supervision_configs (id, chat_id, revision, schema_version, enabled, config, created_by)
        VALUES ($1::uuid, $2, 1, $3, $4, $5, $6)
        RETURNING `+configColumns, id, chat.ID, config.SchemaVersion, config.Enabled, data, createdBy))
	if err != nil {
		return entity.StoredSupervisionConfig{}, err
	}
	return stored, tx.Commit()
}

// ChatConfig implements ports.SupervisedExecutionRepository.
func (r *SupervisedExecutionRepository) ChatConfig(ctx context.Context, chatID string, revision int64) (entity.StoredSupervisionConfig, bool, error) {
	query := `SELECT ` + configColumns + ` FROM supervision_configs WHERE chat_id = $1 AND ($2 = 0 OR revision = $2)
        ORDER BY revision DESC LIMIT 1`
	stored, err := scanConfig(r.db.QueryRowContext(ctx, query, chatID, revision))
	if errors.Is(err, sql.ErrNoRows) {
		return stored, false, nil
	}
	return stored, err == nil, err
}

// RunConfig implements ports.SupervisedExecutionRepository.
func (r *SupervisedExecutionRepository) RunConfig(ctx context.Context, runID string) (entity.StoredSupervisionConfig, bool, error) {
	stored, err := scanConfig(r.db.QueryRowContext(ctx, `SELECT `+configColumns+` FROM supervision_configs WHERE run_id = $1`, runID))
	if errors.Is(err, sql.ErrNoRows) {
		return stored, false, nil
	}
	return stored, err == nil, err
}

const executionColumns = `run_id, config_id::text, status, current_step_id, checkpoint, retry_count, loop_iteration, revision,
    next_action_at, execution_deadline, intervention, COALESCE(lease_owner, ''), lease_expires_at, updated_at`

func scanExecution(row interface{ Scan(...any) error }) (entity.SupervisedExecution, error) {
	var e entity.SupervisedExecution
	var status string
	var checkpoint, intervention []byte
	var next, deadline, lease sql.NullTime
	if err := row.Scan(&e.RunID, &e.ConfigID, &status, &e.CurrentStepID, &checkpoint, &e.RetryCount, &e.LoopIteration, &e.Revision,
		&next, &deadline, &intervention, &e.LeaseOwner, &lease, &e.UpdatedAt); err != nil {
		return e, err
	}
	e.Status = entity.ExecutionStatus(status)
	e.UpdatedAt = e.UpdatedAt.UTC()
	if next.Valid {
		e.NextActionAt = next.Time.UTC()
	}
	if deadline.Valid {
		e.ExecutionDeadline = deadline.Time.UTC()
	}
	if lease.Valid {
		e.LeaseExpiresAt = lease.Time.UTC()
	}
	if err := json.Unmarshal(checkpoint, &e.Checkpoint); err != nil {
		return e, err
	}
	if len(intervention) > 0 && string(intervention) != "null" {
		e.Intervention = &entity.Intervention{}
		if err := json.Unmarshal(intervention, e.Intervention); err != nil {
			return e, err
		}
	}
	return e, nil
}

func nullTime(t time.Time) any {
	if t.IsZero() {
		return nil
	}
	return t
}

func nullJSON(value any) (any, error) {
	if value == nil {
		return nil, nil
	}
	return json.Marshal(value)
}

// StartExecution implements ports.SupervisedExecutionRepository.
func (r *SupervisedExecutionRepository) StartExecution(ctx context.Context, snapshot entity.StoredSupervisionConfig, sourceChatID string, sourceRevision int64,
	execution entity.SupervisedExecution, jobs []entity.SupervisionJob) (entity.SupervisedExecution, bool, error) {
	if !execution.Status.Valid() {
		return entity.SupervisedExecution{}, false, fmt.Errorf("%w: execution status %q", entity.ErrInvalid, execution.Status)
	}
	data, err := json.Marshal(snapshot.Config)
	if err != nil {
		return entity.SupervisedExecution{}, false, err
	}
	checkpoint, err := json.Marshal(execution.Checkpoint)
	if err != nil {
		return entity.SupervisedExecution{}, false, err
	}
	tx, err := r.db.BeginTx(ctx, nil)
	if err != nil {
		return entity.SupervisedExecution{}, false, err
	}
	defer tx.Rollback()
	// Lock the run so concurrent starts serialize; the unique snapshot
	// index decides the winner.
	var exists bool
	if err := tx.QueryRowContext(ctx, `SELECT EXISTS (SELECT 1 FROM runs WHERE id = $1 FOR UPDATE)`, execution.RunID).Scan(&exists); err != nil {
		return entity.SupervisedExecution{}, false, err
	}
	if !exists {
		return entity.SupervisedExecution{}, false, entity.ErrNotFound
	}
	existing, err := scanExecution(tx.QueryRowContext(ctx, `SELECT `+executionColumns+` FROM workflow_execution_states WHERE run_id = $1`, execution.RunID))
	if err == nil {
		return existing, false, nil
	}
	if !errors.Is(err, sql.ErrNoRows) {
		return entity.SupervisedExecution{}, false, err
	}
	if _, err := tx.ExecContext(ctx, `
        INSERT INTO supervision_configs (id, run_id, source_chat_id, source_revision, revision, schema_version, enabled, config, created_by)
        VALUES ($1::uuid, $2, NULLIF($3, ''), NULLIF($4, 0), 1, $5, $6, $7, $8)`,
		snapshot.ID, execution.RunID, sourceChatID, sourceRevision, snapshot.Config.SchemaVersion, snapshot.Config.Enabled, data, snapshot.CreatedBy); err != nil {
		return entity.SupervisedExecution{}, false, err
	}
	created, err := scanExecution(tx.QueryRowContext(ctx, `
        INSERT INTO workflow_execution_states (run_id, config_id, status, current_step_id, checkpoint, retry_count, loop_iteration,
            revision, next_action_at, execution_deadline, lease_owner, lease_expires_at, initiated_by)
        VALUES ($1, $2::uuid, $3, $4, $5, $6, $7, 1, $8, $9, NULLIF($10, ''), $11, $12)
        RETURNING `+executionColumns,
		execution.RunID, snapshot.ID, string(execution.Status), execution.CurrentStepID, checkpoint, execution.RetryCount, execution.LoopIteration,
		nullTime(execution.NextActionAt), nullTime(execution.ExecutionDeadline), execution.LeaseOwner, nullTime(execution.LeaseExpiresAt),
		execution.Checkpoint.Initiator))
	if err != nil {
		return entity.SupervisedExecution{}, false, err
	}
	if err := insertJobs(ctx, tx, jobs, created.Revision); err != nil {
		return entity.SupervisedExecution{}, false, err
	}
	return created, true, tx.Commit()
}

// GetExecution implements ports.SupervisedExecutionRepository.
func (r *SupervisedExecutionRepository) GetExecution(ctx context.Context, runID string) (entity.SupervisedExecution, bool, error) {
	e, err := scanExecution(r.db.QueryRowContext(ctx, `SELECT `+executionColumns+` FROM workflow_execution_states WHERE run_id = $1`, runID))
	if errors.Is(err, sql.ErrNoRows) {
		return e, false, nil
	}
	return e, err == nil, err
}

// Apply implements ports.SupervisedExecutionRepository in one
// transaction: the conditional update on the revision decides between
// concurrent changes, and everything else commits or rolls back with it.
func (r *SupervisedExecutionRepository) Apply(ctx context.Context, change ports.ExecutionChange) (entity.SupervisedExecution, error) {
	e := change.Execution
	if !e.Status.Valid() {
		return entity.SupervisedExecution{}, fmt.Errorf("%w: execution status %q", entity.ErrInvalid, e.Status)
	}
	checkpoint, err := json.Marshal(e.Checkpoint)
	if err != nil {
		return entity.SupervisedExecution{}, err
	}
	var intervention any
	if e.Intervention != nil {
		if intervention, err = nullJSON(e.Intervention); err != nil {
			return entity.SupervisedExecution{}, err
		}
	}
	tx, err := r.db.BeginTx(ctx, nil)
	if err != nil {
		return entity.SupervisedExecution{}, err
	}
	defer tx.Rollback()
	updated, err := scanExecution(tx.QueryRowContext(ctx, `
        UPDATE workflow_execution_states SET
            status = $3, current_step_id = $4, checkpoint = $5, retry_count = $6, loop_iteration = $7,
            next_action_at = $8, intervention = $9, execution_deadline = COALESCE($10, execution_deadline),
            initiated_by = $11, revision = revision + 1, updated_at = NOW()
        WHERE run_id = $1 AND revision = $2
        RETURNING `+executionColumns,
		e.RunID, change.ExpectedRevision, string(e.Status), e.CurrentStepID, checkpoint, e.RetryCount, e.LoopIteration,
		nullTime(e.NextActionAt), intervention, nullTime(e.ExecutionDeadline), e.Checkpoint.Initiator))
	if errors.Is(err, sql.ErrNoRows) {
		return entity.SupervisedExecution{}, entity.ErrStaleRevision
	}
	if err != nil {
		return entity.SupervisedExecution{}, err
	}
	if change.CancelPendingJobs {
		if _, err := tx.ExecContext(ctx, `UPDATE supervision_jobs SET status = 'canceled', lease_owner = NULL, lease_expires_at = NULL, updated_at = NOW()
            WHERE run_id = $1 AND status IN ('pending', 'claimed') AND (kind <> 'execution_deadline' OR $2)`, e.RunID, e.Status.Terminal()); err != nil {
			return entity.SupervisedExecution{}, err
		}
	}
	if err := insertJobs(ctx, tx, change.Jobs, updated.Revision); err != nil {
		return entity.SupervisedExecution{}, err
	}
	for _, d := range change.Decisions {
		details, err := json.Marshal(nonNilMap(d.ErrorDetails))
		if err != nil {
			return entity.SupervisedExecution{}, err
		}
		var snapshot any
		if d.ActorSnapshot != nil {
			if snapshot, err = json.Marshal(d.ActorSnapshot); err != nil {
				return entity.SupervisedExecution{}, err
			}
		}
		initiatedBy := d.InitiatedBy
		if initiatedBy == "" {
			initiatedBy = e.Checkpoint.Initiator
		}
		if _, err := tx.ExecContext(ctx, `
            INSERT INTO supervisor_decisions (id, run_id, step_id, config_id, rule_id, source, action, error_category, error_details,
                explanation, outcome, actor, created_at, resolved_at, actor_snapshot, initiated_by)
            VALUES ($1::uuid, $2, $3, NULLIF($4, '')::uuid, $5, $6, $7, $8, $9, $10, $11, $12, $13, $14, $15, $16)`,
			d.ID, d.RunID, d.StepID, d.ConfigID, d.RuleID, d.Source, d.Action, d.ErrorCategory, details, d.Explanation, d.Outcome, d.Actor,
			d.CreatedAt, nullTime(d.ResolvedAt), snapshot, initiatedBy); err != nil {
			return entity.SupervisedExecution{}, err
		}
	}
	for id, outcome := range change.ResolveDecisions {
		if _, err := tx.ExecContext(ctx, `UPDATE supervisor_decisions SET outcome = $3, resolved_at = NOW() WHERE id = $1::uuid AND run_id = $2`,
			id, e.RunID, outcome); err != nil {
			return entity.SupervisedExecution{}, err
		}
		if _, err := tx.ExecContext(ctx, `INSERT INTO supervisor_decision_events (decision_id, outcome) VALUES ($1::uuid, $2)`, id, outcome); err != nil {
			return entity.SupervisedExecution{}, err
		}
	}
	for _, op := range change.Operations {
		expected, _ := json.Marshal(nonNilMap(op.ExpectedState))
		observed, _ := json.Marshal(nonNilMap(op.ObservedState))
		if _, err := tx.ExecContext(ctx, `
            INSERT INTO supervision_operations (id, run_id, step_id, operation_key, operation_type, status, external_reference, expected_state, observed_state)
            VALUES ($1::uuid, $2, $3, $4, $5, $6, $7, $8, $9)
            ON CONFLICT (run_id, operation_key) DO UPDATE SET status = excluded.status,
                external_reference = CASE WHEN excluded.external_reference = '' THEN supervision_operations.external_reference ELSE excluded.external_reference END,
                observed_state = excluded.observed_state, updated_at = NOW()`,
			op.ID, op.RunID, op.StepID, op.OperationKey, op.OperationType, op.Status, op.ExternalReference, expected, observed); err != nil {
			return entity.SupervisedExecution{}, err
		}
	}
	if c := change.Command; c != nil {
		if _, err := tx.ExecContext(ctx, `
            INSERT INTO supervision_commands (run_id, request_id, fingerprint, actor, command, accepted_revision, result)
            VALUES ($1, $2, $3, $4, $5, $6, $7)`, c.RunID, c.RequestID, c.Fingerprint, c.Actor, c.Command, updated.Revision, c.Result); err != nil {
			if isUniqueViolation(err) {
				return entity.SupervisedExecution{}, entity.ErrIdempotencyConflict
			}
			return entity.SupervisedExecution{}, err
		}
	}
	return updated, tx.Commit()
}

func nonNilMap(m map[string]string) map[string]string {
	if m == nil {
		return map[string]string{}
	}
	return m
}

func insertJobs(ctx context.Context, tx *sql.Tx, jobs []entity.SupervisionJob, revision int64) error {
	for _, j := range jobs {
		if _, err := tx.ExecContext(ctx, `
            INSERT INTO supervision_jobs (id, run_id, step_id, operation_key, kind, attempt_number, due_at, status, execution_revision)
            VALUES ($1::uuid, $2, $3, $4, $5, $6, $7, 'pending', $8)`,
			j.ID, j.RunID, j.StepID, j.OperationKey, j.Kind, j.AttemptNumber, j.DueAt, revision); err != nil {
			return err
		}
	}
	return nil
}

// ClaimExecutions implements ports.SupervisedExecutionRepository.
func (r *SupervisedExecutionRepository) ClaimExecutions(ctx context.Context, owner string, now time.Time, ttl time.Duration) ([]entity.SupervisedExecution, error) {
	rows, err := r.db.QueryContext(ctx, `
        UPDATE workflow_execution_states SET lease_owner = $1, lease_expires_at = $2
        WHERE run_id IN (
            SELECT run_id FROM workflow_execution_states
            WHERE status IN ('pending', 'running', 'retrying', 'waiting', 'paused')
              AND (lease_owner IS NULL OR lease_owner = $1 OR lease_expires_at IS NULL OR lease_expires_at < $3)
            FOR UPDATE SKIP LOCKED)
        RETURNING `+executionColumns, owner, now.Add(ttl), now)
	if err != nil {
		return nil, err
	}
	defer rows.Close()
	var claimed []entity.SupervisedExecution
	for rows.Next() {
		e, err := scanExecution(rows)
		if err != nil {
			return nil, err
		}
		claimed = append(claimed, e)
	}
	return claimed, rows.Err()
}

const jobColumns = `id::text, run_id, step_id, operation_key, kind, attempt_number, due_at, status, COALESCE(lease_owner, ''),
    lease_expires_at, execution_revision`

func scanJob(row interface{ Scan(...any) error }) (entity.SupervisionJob, error) {
	var j entity.SupervisionJob
	var lease sql.NullTime
	err := row.Scan(&j.ID, &j.RunID, &j.StepID, &j.OperationKey, &j.Kind, &j.AttemptNumber, &j.DueAt, &j.Status, &j.LeaseOwner, &lease, &j.ExecutionRevision)
	j.DueAt = j.DueAt.UTC()
	if lease.Valid {
		j.LeaseExpiresAt = lease.Time.UTC()
	}
	return j, err
}

// ClaimDueJobs implements ports.SupervisedExecutionRepository with FOR
// UPDATE SKIP LOCKED, so concurrent workers never claim the same job.
func (r *SupervisedExecutionRepository) ClaimDueJobs(ctx context.Context, owner string, now time.Time, ttl time.Duration, limit int) ([]entity.SupervisionJob, error) {
	rows, err := r.db.QueryContext(ctx, `
        UPDATE supervision_jobs SET status = 'claimed', lease_owner = $1, lease_expires_at = $2, updated_at = NOW()
        WHERE id IN (
            SELECT id FROM supervision_jobs
            WHERE (status = 'pending' AND due_at <= $3) OR (status = 'claimed' AND lease_expires_at < $3)
            ORDER BY due_at
            LIMIT $4
            FOR UPDATE SKIP LOCKED)
        RETURNING `+jobColumns, owner, now.Add(ttl), now, limit)
	if err != nil {
		return nil, err
	}
	defer rows.Close()
	var jobs []entity.SupervisionJob
	for rows.Next() {
		j, err := scanJob(rows)
		if err != nil {
			return nil, err
		}
		jobs = append(jobs, j)
	}
	return jobs, rows.Err()
}

// FinishJob implements ports.SupervisedExecutionRepository. A job another
// worker took over after this one's lease expired is left alone.
func (r *SupervisedExecutionRepository) FinishJob(ctx context.Context, id, owner, status string) error {
	if status != entity.JobCompleted && status != entity.JobCanceled {
		return fmt.Errorf("%w: job status %q", entity.ErrInvalid, status)
	}
	_, err := r.db.ExecContext(ctx, `UPDATE supervision_jobs SET status = $3, lease_expires_at = NULL, updated_at = NOW()
        WHERE id = $1::uuid AND status = 'claimed' AND lease_owner = $2`, id, owner, status)
	return err
}

const decisionColumns = `id::text, run_id, step_id, COALESCE(config_id::text, ''), rule_id, source, action, error_category, error_details,
    explanation, outcome, actor, created_at, resolved_at, actor_snapshot, initiated_by`

// Decisions implements ports.SupervisedExecutionRepository with keyset
// pagination on (created_at, id), newest first.
func (r *SupervisedExecutionRepository) Decisions(ctx context.Context, runID string, limit int, after *ports.DecisionCursor) ([]entity.SupervisorDecision, error) {
	query := `SELECT ` + decisionColumns + ` FROM supervisor_decisions WHERE run_id = $1`
	args := []any{runID}
	if after != nil {
		query += ` AND (created_at, id) < ($2, $3::uuid)`
		args = append(args, after.CreatedAt, after.ID)
	}
	query += fmt.Sprintf(` ORDER BY created_at DESC, id DESC LIMIT %d`, limit)
	rows, err := r.db.QueryContext(ctx, query, args...)
	if err != nil {
		return nil, err
	}
	defer rows.Close()
	decisions := []entity.SupervisorDecision{}
	for rows.Next() {
		var d entity.SupervisorDecision
		var details []byte
		var resolved sql.NullTime
		var snapshot []byte
		if err := rows.Scan(&d.ID, &d.RunID, &d.StepID, &d.ConfigID, &d.RuleID, &d.Source, &d.Action, &d.ErrorCategory, &details,
			&d.Explanation, &d.Outcome, &d.Actor, &d.CreatedAt, &resolved, &snapshot, &d.InitiatedBy); err != nil {
			return nil, err
		}
		if len(snapshot) > 0 {
			d.ActorSnapshot = &entity.AuditActor{}
			if err := json.Unmarshal(snapshot, d.ActorSnapshot); err != nil {
				return nil, err
			}
		}
		d.CreatedAt = d.CreatedAt.UTC()
		if resolved.Valid {
			d.ResolvedAt = resolved.Time.UTC()
		}
		if err := json.Unmarshal(details, &d.ErrorDetails); err != nil {
			return nil, err
		}
		decisions = append(decisions, d)
	}
	return decisions, rows.Err()
}

// Command implements ports.SupervisedExecutionRepository.
func (r *SupervisedExecutionRepository) Command(ctx context.Context, runID, requestID string) (entity.StoredCommand, bool, error) {
	var c entity.StoredCommand
	err := r.db.QueryRowContext(ctx, `SELECT run_id, request_id, fingerprint, actor, command, accepted_revision, result, created_at
        FROM supervision_commands WHERE run_id = $1 AND request_id = $2`, runID, requestID).
		Scan(&c.RunID, &c.RequestID, &c.Fingerprint, &c.Actor, &c.Command, &c.AcceptedRevision, &c.Result, &c.CreatedAt)
	if errors.Is(err, sql.ErrNoRows) {
		return c, false, nil
	}
	return c, err == nil, err
}

// Operation implements ports.SupervisedExecutionRepository.
func (r *SupervisedExecutionRepository) Operation(ctx context.Context, runID, key string) (entity.SupervisionOperation, bool, error) {
	var op entity.SupervisionOperation
	var expected, observed []byte
	err := r.db.QueryRowContext(ctx, `SELECT id::text, run_id, step_id, operation_key, operation_type, status, external_reference,
        expected_state, observed_state, updated_at FROM supervision_operations WHERE run_id = $1 AND operation_key = $2`, runID, key).
		Scan(&op.ID, &op.RunID, &op.StepID, &op.OperationKey, &op.OperationType, &op.Status, &op.ExternalReference, &expected, &observed, &op.UpdatedAt)
	if errors.Is(err, sql.ErrNoRows) {
		return op, false, nil
	}
	if err != nil {
		return op, false, err
	}
	op.UpdatedAt = op.UpdatedAt.UTC()
	if err := json.Unmarshal(expected, &op.ExpectedState); err != nil {
		return op, false, err
	}
	return op, true, json.Unmarshal(observed, &op.ObservedState)
}

// newID returns a random (version 4) UUID.
func newID() (string, error) {
	var b [16]byte
	if _, err := rand.Read(b[:]); err != nil {
		return "", err
	}
	b[6] = b[6]&0x0f | 0x40
	b[8] = b[8]&0x3f | 0x80
	return fmt.Sprintf("%x-%x-%x-%x-%x", b[0:4], b[4:6], b[6:8], b[8:10], b[10:16]), nil
}

// PendingJobs implements ports.SupervisedExecutionRepository.
func (r *SupervisedExecutionRepository) PendingJobs(ctx context.Context) (int, error) {
	var n int
	err := r.db.QueryRowContext(ctx, `SELECT COUNT(*) FROM supervision_jobs WHERE status IN ('pending', 'claimed')`).Scan(&n)
	return n, err
}
