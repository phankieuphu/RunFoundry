package provider

import (
	"context"
	"database/sql"
	"fmt"
)

type migration struct {
	version int
	name    string
	sql     string
	// reversible lets RollbackMigration unrecord the migration. Rollback
	// never deletes data: it runs down (which must be non-destructive, and
	// may be empty) and removes the version, so older binaries run while
	// the data stays for a later upgrade, which re-applies sql idempotently.
	reversible bool
	down       string
	// purge deletes the data the migration added. Only PurgeMigrationData
	// runs it, after a rollback and with explicit confirmation.
	purge string
}

// migrations are strictly additive and idempotent so existing ai-workflow-runner
// databases upgrade seamlessly to RunFoundry without data loss.
var migrations = []migration{
	{
		version: 1,
		name:    "baseline_runs_attempts_chats",
		sql: `
CREATE TABLE IF NOT EXISTS runs (
    id TEXT PRIMARY KEY,
    created TIMESTAMPTZ NOT NULL,
    data JSONB NOT NULL
);
CREATE INDEX IF NOT EXISTS runs_created_idx ON runs (created DESC);

CREATE TABLE IF NOT EXISTS attempts (
    run_id TEXT NOT NULL REFERENCES runs(id) ON DELETE CASCADE,
    sequence INTEGER NOT NULL,
    data JSONB NOT NULL,
    PRIMARY KEY (run_id, sequence)
);

CREATE TABLE IF NOT EXISTS chats (
    id TEXT PRIMARY KEY,
    provider TEXT NOT NULL,
    title TEXT NOT NULL,
    created TIMESTAMPTZ NOT NULL,
    updated TIMESTAMPTZ NOT NULL,
    data JSONB NOT NULL
);
CREATE INDEX IF NOT EXISTS chats_updated_idx ON chats (updated DESC);
`,
	},
	{
		version: 2,
		name:    "runfoundry_indexed_columns_and_platform_tables",
		sql: `
ALTER TABLE runs ADD COLUMN IF NOT EXISTS workflow_id TEXT;
ALTER TABLE runs ADD COLUMN IF NOT EXISTS state TEXT;
UPDATE runs
   SET workflow_id = COALESCE(workflow_id, data->'Definition'->>'ID'),
       state = COALESCE(state, data->>'State')
 WHERE workflow_id IS NULL OR state IS NULL;
CREATE INDEX IF NOT EXISTS runs_workflow_created_idx ON runs (workflow_id, created DESC);
CREATE INDEX IF NOT EXISTS runs_state_idx ON runs (state);

CREATE TABLE IF NOT EXISTS approvals (
    id TEXT PRIMARY KEY,
    run_id TEXT NOT NULL REFERENCES runs(id) ON DELETE CASCADE,
    step_id TEXT NOT NULL,
    status TEXT NOT NULL CHECK (status IN ('pending', 'approved', 'rejected')),
    decided_by TEXT NOT NULL DEFAULT '',
    comment TEXT NOT NULL DEFAULT '',
    created_at TIMESTAMPTZ NOT NULL DEFAULT NOW(),
    decided_at TIMESTAMPTZ
);
CREATE INDEX IF NOT EXISTS approvals_run_idx ON approvals (run_id);

CREATE TABLE IF NOT EXISTS artifacts (
    id TEXT PRIMARY KEY,
    run_id TEXT NOT NULL REFERENCES runs(id) ON DELETE CASCADE,
    step_id TEXT NOT NULL DEFAULT '',
    name TEXT NOT NULL,
    content_type TEXT NOT NULL DEFAULT 'text/markdown',
    size_bytes BIGINT NOT NULL DEFAULT 0,
    storage_path TEXT NOT NULL DEFAULT '',
    created_at TIMESTAMPTZ NOT NULL DEFAULT NOW()
);
CREATE INDEX IF NOT EXISTS artifacts_run_idx ON artifacts (run_id);

CREATE TABLE IF NOT EXISTS audit_logs (
    id BIGSERIAL PRIMARY KEY,
    run_id TEXT REFERENCES runs(id) ON DELETE SET NULL,
    actor TEXT NOT NULL DEFAULT 'system',
    action TEXT NOT NULL,
    metadata JSONB NOT NULL DEFAULT '{}'::jsonb,
    created_at TIMESTAMPTZ NOT NULL DEFAULT NOW()
);
CREATE INDEX IF NOT EXISTS audit_logs_created_idx ON audit_logs (created_at DESC);
`,
	},
	{
		// Run model snapshots live in the run's JSONB data (SelectedModelID,
		// EffectiveModels), which older runs simply lack: no backfill.
		version: 3,
		name:    "model_preferences_and_run_supervision",
		sql: `
CREATE TABLE IF NOT EXISTS user_model_preferences (
    principal_id TEXT PRIMARY KEY,
    model_id TEXT NOT NULL,
    created_at TIMESTAMPTZ NOT NULL DEFAULT NOW(),
    updated_at TIMESTAMPTZ NOT NULL DEFAULT NOW(),
    CONSTRAINT model_id_not_empty CHECK (length(trim(model_id)) > 0),
    CONSTRAINT principal_id_not_empty CHECK (length(trim(principal_id)) > 0)
);

CREATE TABLE IF NOT EXISTS run_supervisions (
    run_id TEXT PRIMARY KEY REFERENCES runs(id) ON DELETE CASCADE,
    session_id UUID NOT NULL UNIQUE,
    requested_by TEXT NOT NULL,
    status TEXT NOT NULL,
    error_code TEXT,
    created_at TIMESTAMPTZ NOT NULL DEFAULT NOW(),
    updated_at TIMESTAMPTZ NOT NULL DEFAULT NOW(),
    started_at TIMESTAMPTZ,
    completed_at TIMESTAMPTZ,
    revision BIGINT NOT NULL DEFAULT 1,
    CONSTRAINT valid_supervision_status CHECK (
        status IN ('starting', 'active', 'waiting_for_user', 'completed', 'failed')
    ),
    CONSTRAINT valid_supervision_revision CHECK (revision > 0)
);

CREATE INDEX IF NOT EXISTS run_supervisions_recovery_idx
    ON run_supervisions (status, updated_at)
    WHERE status IN ('starting', 'active', 'waiting_for_user');
`,
		// Older versions ignore these tables, so a rollback keeps them and
		// their data; re-applying version 3 finds them in place.
		reversible: true,
		purge: `
DROP INDEX IF EXISTS run_supervisions_recovery_idx;
DROP TABLE IF EXISTS run_supervisions;
DROP TABLE IF EXISTS user_model_preferences;
`,
	},
	{
		// Chat policies (chat_id set, one row per revision) and the
		// immutable snapshot each supervised run executes with (run_id set).
		// chat_id gets its foreign key in version 8, once the chat and its
		// first policy are written in one transaction. Snapshots carry the chat
		// they came from without a key, so no chat change affects them.
		version: 4,
		name:    "supervision_policies",
		sql: `
CREATE TABLE IF NOT EXISTS supervision_configs (
    id UUID PRIMARY KEY,
    chat_id TEXT,
    run_id TEXT REFERENCES runs(id) ON DELETE CASCADE,
    source_chat_id TEXT,
    source_revision BIGINT,
    revision BIGINT NOT NULL,
    schema_version INTEGER NOT NULL,
    enabled BOOLEAN NOT NULL,
    config JSONB NOT NULL,
    created_by TEXT NOT NULL,
    created_at TIMESTAMPTZ NOT NULL DEFAULT NOW(),
    CONSTRAINT supervision_config_owner CHECK ((chat_id IS NULL) <> (run_id IS NULL)),
    CONSTRAINT supervision_config_revision CHECK (revision > 0),
    CONSTRAINT supervision_config_schema CHECK (schema_version > 0),
    CONSTRAINT supervision_config_created_by CHECK (length(trim(created_by)) > 0)
);
CREATE UNIQUE INDEX IF NOT EXISTS supervision_config_chat_revision_idx
    ON supervision_configs (chat_id, revision) WHERE chat_id IS NOT NULL;
CREATE UNIQUE INDEX IF NOT EXISTS supervision_config_run_idx
    ON supervision_configs (run_id) WHERE run_id IS NOT NULL;
`,
		reversible: true,
		purge: `
DROP INDEX IF EXISTS supervision_config_run_idx;
DROP INDEX IF EXISTS supervision_config_chat_revision_idx;
DROP TABLE IF EXISTS supervision_configs CASCADE;
`,
	},
	{
		version: 5,
		name:    "supervision_execution",
		sql: `
CREATE TABLE IF NOT EXISTS workflow_execution_states (
    run_id TEXT PRIMARY KEY REFERENCES runs(id) ON DELETE CASCADE,
    config_id UUID NOT NULL REFERENCES supervision_configs(id),
    status TEXT NOT NULL,
    current_step_id TEXT NOT NULL DEFAULT '',
    checkpoint JSONB NOT NULL DEFAULT '{}'::jsonb,
    retry_count INTEGER NOT NULL DEFAULT 0,
    loop_iteration INTEGER NOT NULL DEFAULT 0,
    revision BIGINT NOT NULL DEFAULT 1,
    next_action_at TIMESTAMPTZ,
    execution_deadline TIMESTAMPTZ,
    intervention JSONB,
    lease_owner TEXT,
    lease_expires_at TIMESTAMPTZ,
    created_at TIMESTAMPTZ NOT NULL DEFAULT NOW(),
    updated_at TIMESTAMPTZ NOT NULL DEFAULT NOW(),
    CONSTRAINT valid_execution_status CHECK (
        status IN ('pending', 'running', 'retrying', 'waiting', 'paused', 'stopped', 'completed', 'failed')
    ),
    CONSTRAINT valid_execution_revision CHECK (revision > 0),
    CONSTRAINT valid_execution_counters CHECK (retry_count >= 0 AND loop_iteration >= 0)
);
CREATE INDEX IF NOT EXISTS execution_recovery_idx
    ON workflow_execution_states (lease_expires_at)
    WHERE status IN ('pending', 'running', 'retrying', 'waiting', 'paused');

CREATE TABLE IF NOT EXISTS supervision_jobs (
    id UUID PRIMARY KEY,
    run_id TEXT NOT NULL REFERENCES runs(id) ON DELETE CASCADE,
    step_id TEXT NOT NULL DEFAULT '',
    operation_key TEXT NOT NULL DEFAULT '',
    kind TEXT NOT NULL,
    attempt_number INTEGER NOT NULL DEFAULT 0,
    due_at TIMESTAMPTZ NOT NULL,
    status TEXT NOT NULL DEFAULT 'pending',
    lease_owner TEXT,
    lease_expires_at TIMESTAMPTZ,
    execution_revision BIGINT NOT NULL,
    created_at TIMESTAMPTZ NOT NULL DEFAULT NOW(),
    updated_at TIMESTAMPTZ NOT NULL DEFAULT NOW(),
    CONSTRAINT valid_job_kind CHECK (kind IN ('retry', 'check', 'intervention_deadline', 'execution_deadline')),
    CONSTRAINT valid_job_status CHECK (status IN ('pending', 'claimed', 'completed', 'canceled')),
    CONSTRAINT valid_job_attempt CHECK (attempt_number >= 0),
    CONSTRAINT valid_job_revision CHECK (execution_revision > 0)
);
CREATE INDEX IF NOT EXISTS supervision_jobs_due_idx ON supervision_jobs (due_at) WHERE status = 'pending';
CREATE INDEX IF NOT EXISTS supervision_jobs_lease_idx ON supervision_jobs (lease_expires_at) WHERE status = 'claimed';
CREATE INDEX IF NOT EXISTS supervision_jobs_run_idx ON supervision_jobs (run_id) WHERE status IN ('pending', 'claimed');
-- One scheduled retry per logical attempt of a step.
CREATE UNIQUE INDEX IF NOT EXISTS supervision_jobs_attempt_idx
    ON supervision_jobs (run_id, step_id, kind, attempt_number)
    WHERE kind = 'retry' AND status IN ('pending', 'claimed');
`,
		reversible: true,
		purge: `
DROP TABLE IF EXISTS supervision_jobs;
DROP TABLE IF EXISTS workflow_execution_states;
`,
	},
	{
		version: 6,
		name:    "supervision_audit",
		sql: `
CREATE TABLE IF NOT EXISTS supervisor_decisions (
    id UUID PRIMARY KEY,
    run_id TEXT NOT NULL REFERENCES runs(id) ON DELETE CASCADE,
    step_id TEXT NOT NULL DEFAULT '',
    config_id UUID REFERENCES supervision_configs(id),
    rule_id TEXT NOT NULL DEFAULT '',
    source TEXT NOT NULL,
    action TEXT NOT NULL,
    error_category TEXT NOT NULL DEFAULT '',
    error_details JSONB NOT NULL DEFAULT '{}'::jsonb,
    explanation TEXT NOT NULL,
    outcome TEXT NOT NULL,
    actor TEXT NOT NULL,
    created_at TIMESTAMPTZ NOT NULL DEFAULT NOW(),
    resolved_at TIMESTAMPTZ,
    CONSTRAINT valid_decision_source CHECK (source IN ('rule', 'default', 'ai', 'human', 'safety')),
    CONSTRAINT valid_decision_action CHECK (action IN ('retry', 'fix_and_retry', 'continue', 'wait', 'pause', 'stop')),
    CONSTRAINT valid_decision_outcome CHECK (outcome IN ('pending', 'succeeded', 'failed', 'blocked'))
);
CREATE INDEX IF NOT EXISTS supervisor_decisions_history_idx
    ON supervisor_decisions (run_id, created_at DESC, id DESC);

-- Append-only record of decision outcome changes; decision facts stay.
CREATE TABLE IF NOT EXISTS supervisor_decision_events (
    id BIGSERIAL PRIMARY KEY,
    decision_id UUID NOT NULL REFERENCES supervisor_decisions(id) ON DELETE CASCADE,
    outcome TEXT NOT NULL,
    created_at TIMESTAMPTZ NOT NULL DEFAULT NOW()
);
CREATE INDEX IF NOT EXISTS supervisor_decision_events_decision_idx ON supervisor_decision_events (decision_id);

CREATE TABLE IF NOT EXISTS supervision_operations (
    id UUID PRIMARY KEY,
    run_id TEXT NOT NULL REFERENCES runs(id) ON DELETE CASCADE,
    step_id TEXT NOT NULL,
    operation_key TEXT NOT NULL,
    operation_type TEXT NOT NULL,
    status TEXT NOT NULL,
    external_reference TEXT NOT NULL DEFAULT '',
    expected_state JSONB NOT NULL DEFAULT '{}'::jsonb,
    observed_state JSONB NOT NULL DEFAULT '{}'::jsonb,
    created_at TIMESTAMPTZ NOT NULL DEFAULT NOW(),
    updated_at TIMESTAMPTZ NOT NULL DEFAULT NOW(),
    CONSTRAINT valid_operation_status CHECK (status IN ('intended', 'pending', 'succeeded', 'failed', 'uncertain'))
);
CREATE UNIQUE INDEX IF NOT EXISTS supervision_operations_key_idx ON supervision_operations (run_id, operation_key);

CREATE TABLE IF NOT EXISTS supervision_commands (
    run_id TEXT NOT NULL REFERENCES runs(id) ON DELETE CASCADE,
    request_id TEXT NOT NULL,
    fingerprint TEXT NOT NULL,
    actor TEXT NOT NULL,
    command TEXT NOT NULL,
    accepted_revision BIGINT NOT NULL,
    result JSONB NOT NULL,
    created_at TIMESTAMPTZ NOT NULL DEFAULT NOW(),
    CONSTRAINT valid_command CHECK (command IN ('stop', 'continue', 'retry', 'resume', 'resolve')),
    CONSTRAINT valid_command_request CHECK (length(trim(request_id)) > 0)
);
CREATE UNIQUE INDEX IF NOT EXISTS supervision_commands_request_idx ON supervision_commands (run_id, request_id);
`,
		reversible: true,
		purge: `
DROP TABLE IF EXISTS supervision_commands;
DROP TABLE IF EXISTS supervision_operations;
DROP TABLE IF EXISTS supervisor_decision_events;
DROP TABLE IF EXISTS supervisor_decisions;
`,
	},
	{
		// AI-assisted diagnosis runs as a durable job too. Widening the
		// constraint is harmless to older binaries, so rollback keeps it.
		version: 7,
		name:    "supervision_diagnosis_jobs",
		sql: `
ALTER TABLE supervision_jobs DROP CONSTRAINT IF EXISTS valid_job_kind;
ALTER TABLE supervision_jobs ADD CONSTRAINT valid_job_kind
    CHECK (kind IN ('retry', 'check', 'intervention_deadline', 'execution_deadline', 'diagnose'));
`,
		reversible: true,
	},
	{
		// A chat and its first policy are now stored in one transaction, so
		// chat policies get a foreign key: no new policy without its chat,
		// and deleting a chat deletes its policy revisions. NOT VALID keeps
		// the migration additive: rows an earlier policy-first write left
		// behind are not checked or deleted. Run snapshots (run_id set,
		// chat_id NULL) keep only source_chat_id, without a key, so no chat
		// change ever affects a run's snapshot. Rollback drops the key,
		// because older binaries store the policy before its chat.
		version: 8,
		name:    "supervision_chat_policy_foreign_key",
		sql: `
ALTER TABLE supervision_configs DROP CONSTRAINT IF EXISTS supervision_configs_chat_fk;
ALTER TABLE supervision_configs ADD CONSTRAINT supervision_configs_chat_fk
    FOREIGN KEY (chat_id) REFERENCES chats(id) ON DELETE CASCADE NOT VALID;
`,
		reversible: true,
		down:       `ALTER TABLE supervision_configs DROP CONSTRAINT IF EXISTS supervision_configs_chat_fk;`,
	},
}

// runMigrations applies any pending versioned SQL migrations inside transactions.
func runMigrations(ctx context.Context, db *sql.DB) error {
	if _, err := db.ExecContext(ctx, `
		CREATE TABLE IF NOT EXISTS schema_migrations (
			version INTEGER PRIMARY KEY,
			name TEXT NOT NULL,
			applied_at TIMESTAMPTZ NOT NULL DEFAULT NOW()
		);
	`); err != nil {
		return fmt.Errorf("ensure schema_migrations: %w", err)
	}

	for _, m := range migrations {
		var exists bool
		if err := db.QueryRowContext(ctx, `SELECT EXISTS (SELECT 1 FROM schema_migrations WHERE version = $1)`, m.version).Scan(&exists); err != nil {
			return fmt.Errorf("check migration %d (%s): %w", m.version, m.name, err)
		}
		if exists {
			continue
		}
		tx, err := db.BeginTx(ctx, nil)
		if err != nil {
			return fmt.Errorf("begin migration %d (%s): %w", m.version, m.name, err)
		}
		if _, err := tx.ExecContext(ctx, m.sql); err != nil {
			tx.Rollback()
			return fmt.Errorf("apply migration %d (%s): %w", m.version, m.name, err)
		}
		if _, err := tx.ExecContext(ctx, `INSERT INTO schema_migrations (version, name) VALUES ($1, $2)`, m.version, m.name); err != nil {
			tx.Rollback()
			return fmt.Errorf("record migration %d (%s): %w", m.version, m.name, err)
		}
		if err := tx.Commit(); err != nil {
			return fmt.Errorf("commit migration %d (%s): %w", m.version, m.name, err)
		}
	}
	return nil
}

// RollbackMigration unrecords migration version in the schema db uses, when
// it is the newest applied one and reversible, so an older binary can run.
// It never deletes data: the tables the migration added stay, and applying
// it again reuses them. It is for operators downgrading the binary: the
// application never calls it. PurgeMigrationData deletes the data.
func RollbackMigration(ctx context.Context, db *sql.DB, version int) error {
	target, err := findMigration(version)
	if err != nil {
		return err
	}
	if !target.reversible {
		return fmt.Errorf("migration %d (%s) cannot be reversed", target.version, target.name)
	}
	tx, err := db.BeginTx(ctx, nil)
	if err != nil {
		return err
	}
	defer tx.Rollback()
	var newest sql.NullInt64
	if err := tx.QueryRowContext(ctx, `SELECT MAX(version) FROM schema_migrations`).Scan(&newest); err != nil {
		return fmt.Errorf("read applied migrations: %w", err)
	}
	if !newest.Valid || int(newest.Int64) != version {
		return fmt.Errorf("migration %d is not the newest applied migration", version)
	}
	if target.down != "" {
		if _, err := tx.ExecContext(ctx, target.down); err != nil {
			return fmt.Errorf("reverse migration %d (%s): %w", target.version, target.name, err)
		}
	}
	if _, err := tx.ExecContext(ctx, `DELETE FROM schema_migrations WHERE version = $1`, version); err != nil {
		return err
	}
	return tx.Commit()
}

// PurgeMigrationData permanently deletes the tables and data migration
// version added. It is a separate, explicitly authorized administrative
// operation: the migration must already be rolled back, and confirm must
// be the migration's name.
func PurgeMigrationData(ctx context.Context, db *sql.DB, version int, confirm string) error {
	target, err := findMigration(version)
	if err != nil {
		return err
	}
	if target.purge == "" {
		return fmt.Errorf("migration %d (%s) has no data to purge", target.version, target.name)
	}
	if confirm != target.name {
		return fmt.Errorf("purging the data of migration %d deletes it permanently; confirm with its name %q", target.version, target.name)
	}
	tx, err := db.BeginTx(ctx, nil)
	if err != nil {
		return err
	}
	defer tx.Rollback()
	var applied bool
	if err := tx.QueryRowContext(ctx, `SELECT EXISTS (SELECT 1 FROM schema_migrations WHERE version = $1)`, version).Scan(&applied); err != nil {
		return fmt.Errorf("read applied migrations: %w", err)
	}
	if applied {
		return fmt.Errorf("migration %d is applied; roll it back before purging its data", version)
	}
	if _, err := tx.ExecContext(ctx, target.purge); err != nil {
		return fmt.Errorf("purge migration %d (%s): %w", target.version, target.name, err)
	}
	return tx.Commit()
}

func findMigration(version int) (*migration, error) {
	for i := range migrations {
		if migrations[i].version == version {
			return &migrations[i], nil
		}
	}
	return nil, fmt.Errorf("unknown migration %d", version)
}
