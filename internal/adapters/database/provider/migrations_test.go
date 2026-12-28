package provider

import (
	"context"
	"crypto/rand"
	"database/sql"
	"encoding/hex"
	"os"
	"testing"

	"github.com/jackc/pgx/v5"
	"github.com/jackc/pgx/v5/stdlib"
)

// testSchemaDB returns a connection pool whose search_path is a fresh
// schema, dropped when the test ends. It skips without Postgres.
func testSchemaDB(t *testing.T) *sql.DB {
	t.Helper()
	dsn := os.Getenv("TEST_DATABASE_URL")
	if dsn == "" {
		dsn = os.Getenv("DATABASE_URL")
	}
	if dsn == "" {
		dsn = "postgres://localhost:5432/runfoundry?sslmode=disable"
	}
	admin, err := sql.Open("pgx", dsn)
	if err != nil {
		t.Fatal(err)
	}
	if err := admin.Ping(); err != nil {
		admin.Close()
		t.Skipf("Postgres not available: %v", err)
	}
	var suffix [6]byte
	rand.Read(suffix[:])
	schema := "test_" + hex.EncodeToString(suffix[:])
	if _, err := admin.Exec("CREATE SCHEMA " + schema); err != nil {
		t.Fatal(err)
	}
	cfg, err := pgx.ParseConfig(dsn)
	if err != nil {
		t.Fatal(err)
	}
	cfg.RuntimeParams["search_path"] = schema
	db := stdlib.OpenDB(*cfg)
	t.Cleanup(func() {
		db.Close()
		admin.Exec("DROP SCHEMA IF EXISTS " + schema + " CASCADE")
		admin.Close()
	})
	return db
}

func tableExists(t *testing.T, db *sql.DB, name string) bool {
	t.Helper()
	var exists bool
	if err := db.QueryRow(`SELECT to_regclass($1) IS NOT NULL`, name).Scan(&exists); err != nil {
		t.Fatal(err)
	}
	return exists
}

func TestMigrationV3UpgradesPopulatedDatabase(t *testing.T) {
	db := testSchemaDB(t)
	ctx := context.Background()
	all := migrations
	migrations = all[:2]
	err := runMigrations(ctx, db)
	migrations = all
	if err != nil {
		t.Fatal(err)
	}
	// A run stored before version 3, without model fields.
	if _, err := db.Exec(`INSERT INTO runs (id, created, data) VALUES ('old', NOW(),
		'{"ID":"old","Definition":{"Version":1,"ID":"w","Steps":[]},"Brief":"b","State":"failed","Created":"2025-01-01T00:00:00Z"}')`); err != nil {
		t.Fatal(err)
	}
	for range 2 { // applying twice is a no-op
		if err := runMigrations(ctx, db); err != nil {
			t.Fatal(err)
		}
	}
	for _, table := range []string{"user_model_preferences", "run_supervisions", "run_supervisions_recovery_idx"} {
		if !tableExists(t, db, table) {
			t.Fatalf("%s missing after migration", table)
		}
	}
	var brief string
	if err := db.QueryRow(`SELECT data->>'Brief' FROM runs WHERE id = 'old'`).Scan(&brief); err != nil || brief != "b" {
		t.Fatalf("historical run: %q %v", brief, err)
	}
	var version int
	db.QueryRow(`SELECT MAX(version) FROM schema_migrations`).Scan(&version)
	if newest := migrations[len(migrations)-1].version; version != newest {
		t.Fatalf("version = %d, want %d", version, newest)
	}

	// Constraints.
	if _, err := db.Exec(`INSERT INTO user_model_preferences (principal_id, model_id) VALUES ('a', '  ')`); err == nil {
		t.Fatal("empty model id accepted")
	}
	if _, err := db.Exec(`INSERT INTO run_supervisions (run_id, session_id, requested_by, status)
		VALUES ('old', gen_random_uuid(), 'local', 'bogus')`); err == nil {
		t.Fatal("invalid status accepted")
	}
	if _, err := db.Exec(`INSERT INTO run_supervisions (run_id, session_id, requested_by, status)
		VALUES ('missing', gen_random_uuid(), 'local', 'active')`); err == nil {
		t.Fatal("supervision of a missing run accepted")
	}
	if _, err := db.Exec(`INSERT INTO run_supervisions (run_id, session_id, requested_by, status)
		VALUES ('old', gen_random_uuid(), 'local', 'active')`); err != nil {
		t.Fatal(err)
	}
	if _, err := db.Exec(`INSERT INTO run_supervisions (run_id, session_id, requested_by, status)
		VALUES ('old', gen_random_uuid(), 'local', 'active')`); err == nil {
		t.Fatal("second session for one run accepted")
	}
	// Deleting a run deletes its session.
	db.Exec(`DELETE FROM runs WHERE id = 'old'`)
	var n int
	db.QueryRow(`SELECT COUNT(*) FROM run_supervisions`).Scan(&n)
	if n != 0 {
		t.Fatalf("%d sessions left after their run was deleted", n)
	}
}

func TestMigrationV3Rollback(t *testing.T) {
	db := testSchemaDB(t)
	ctx := context.Background()
	// Version 3 as the newest migration, as it was when it shipped.
	all := migrations
	migrations = all[:3]
	t.Cleanup(func() { migrations = all })
	if err := runMigrations(ctx, db); err != nil {
		t.Fatal(err)
	}
	if _, err := db.ExecContext(ctx, `INSERT INTO user_model_preferences (principal_id, model_id) VALUES ('local', 'claude:opus')`); err != nil {
		t.Fatal(err)
	}
	if err := RollbackMigration(ctx, db, 2); err == nil {
		t.Fatal("rolled back a migration that is not the newest")
	}
	if err := PurgeMigrationData(ctx, db, 3, "model_preferences_and_run_supervision"); err == nil {
		t.Fatal("purged the data of an applied migration")
	}
	if err := RollbackMigration(ctx, db, 3); err != nil {
		t.Fatal(err)
	}
	// Rollback keeps the data for a later upgrade.
	if !tableExists(t, db, "run_supervisions") || !tableExists(t, db, "user_model_preferences") || !tableExists(t, db, "runs") {
		t.Fatal("rollback dropped tables")
	}
	var applied bool
	if err := db.QueryRowContext(ctx, `SELECT EXISTS (SELECT 1 FROM schema_migrations WHERE version = 3)`).Scan(&applied); err != nil || applied {
		t.Fatalf("version 3 still recorded: %v %v", applied, err)
	}
	if err := runMigrations(ctx, db); err != nil {
		t.Fatal(err)
	}
	var model string
	if err := db.QueryRowContext(ctx, `SELECT model_id FROM user_model_preferences WHERE principal_id = 'local'`).Scan(&model); err != nil || model != "claude:opus" {
		t.Fatalf("preference lost across rollback and re-apply: %q %v", model, err)
	}

	// Purging is separate, needs the migration rolled back and its name.
	if err := RollbackMigration(ctx, db, 3); err != nil {
		t.Fatal(err)
	}
	if err := PurgeMigrationData(ctx, db, 3, "yes"); err == nil {
		t.Fatal("purged without the migration's name")
	}
	if err := PurgeMigrationData(ctx, db, 3, "model_preferences_and_run_supervision"); err != nil {
		t.Fatal(err)
	}
	if tableExists(t, db, "run_supervisions") || tableExists(t, db, "user_model_preferences") || !tableExists(t, db, "runs") {
		t.Fatal("purge left the wrong tables")
	}
}
