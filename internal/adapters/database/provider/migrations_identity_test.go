package provider

import (
	"context"
	"testing"
)

// Upgrading a populated version 8 database adds the identity tables and
// attribution columns without touching existing supervision records.
func TestIdentityMigrationsUpgradeVersion8(t *testing.T) {
	db := testSchemaDB(t)
	ctx := context.Background()
	all := migrations
	migrations = all[:8]
	err := runMigrations(ctx, db)
	migrations = all
	if err != nil {
		t.Fatal(err)
	}
	for _, statement := range []string{
		`INSERT INTO runs (id, created, data) VALUES ('r1', NOW(), '{"ID":"r1"}')`,
		`INSERT INTO chats (id, provider, title, created, updated, data) VALUES ('c', 'claude', 't', NOW(), NOW(), '{}')`,
		`INSERT INTO supervision_configs (id, run_id, revision, schema_version, enabled, config, created_by)
		 VALUES ('00000000-0000-4000-8000-000000000001', 'r1', 1, 1, true, '{}', 'token:abc')`,
		`INSERT INTO workflow_execution_states (run_id, config_id, status) VALUES ('r1', '00000000-0000-4000-8000-000000000001', 'paused')`,
		`INSERT INTO supervisor_decisions (id, run_id, source, action, explanation, outcome, actor)
		 VALUES ('00000000-0000-4000-8000-000000000002', 'r1', 'human', 'stop', 'Stopped.', 'succeeded', 'local')`,
	} {
		if _, err := db.Exec(statement); err != nil {
			t.Fatal(err)
		}
	}
	for range 2 { // idempotent
		if err := runMigrations(ctx, db); err != nil {
			t.Fatal(err)
		}
	}
	for _, table := range []string{"users", "user_credentials", "user_sessions", "personal_access_tokens", "identity_setup_tokens", "security_audit_events"} {
		if !tableExists(t, db, table) {
			t.Fatalf("missing %s", table)
		}
	}
	var actor, initiated, executionInitiator, createdBy string
	var snapshot *string
	if err := db.QueryRow(`SELECT actor, initiated_by, actor_snapshot::text FROM supervisor_decisions`).Scan(&actor, &initiated, &snapshot); err != nil {
		t.Fatal(err)
	}
	if actor != "local" || initiated != "" || snapshot != nil {
		t.Fatalf("historical decision rewritten: %q %q %v", actor, initiated, snapshot)
	}
	db.QueryRow(`SELECT initiated_by FROM workflow_execution_states`).Scan(&executionInitiator)
	db.QueryRow(`SELECT created_by FROM supervision_configs`).Scan(&createdBy)
	if executionInitiator != "" || createdBy != "token:abc" {
		t.Fatalf("execution %q, config %q", executionInitiator, createdBy)
	}
	// Constraints hold.
	if _, err := db.Exec(`INSERT INTO users (id, username, display_name, role, created_by) VALUES (gen_random_uuid(), 'x', 'X', 'owner', 't')`); err == nil {
		t.Fatal("unknown role accepted")
	}
	if _, err := db.Exec(`INSERT INTO users (id, username, display_name, role, created_by) VALUES (gen_random_uuid(), 'Mixed', 'X', 'admin', 't')`); err == nil {
		t.Fatal("a non-normalized username was accepted")
	}
}
