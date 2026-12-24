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
