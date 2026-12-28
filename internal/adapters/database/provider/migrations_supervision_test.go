package provider

import (
	"context"
	"testing"
)

func TestSupervisionMigrationsUpgradeAndConstrain(t *testing.T) {
	db := testSchemaDB(t)
	ctx := context.Background()
	all := migrations
	migrations = all[:3]
	err := runMigrations(ctx, db)
	migrations = all
	if err != nil {
		t.Fatal(err)
	}
	// Data written before the supervise-mode migrations.
	if _, err := db.Exec(`INSERT INTO runs (id, created, data) VALUES ('r1', NOW(), '{"ID":"r1","State":"failed"}')`); err != nil {
		t.Fatal(err)
	}
	if _, err := db.Exec(`INSERT INTO run_supervisions (run_id, session_id, requested_by, status)
		VALUES ('r1', gen_random_uuid(), 'local', 'active')`); err != nil {
		t.Fatal(err)
	}
	if _, err := db.Exec(`INSERT INTO chats (id, provider, title, created, updated, data) VALUES ('c', 'claude', 't', NOW(), NOW(), '{}')`); err != nil {
		t.Fatal(err)
	}
	for range 2 {
		if err := runMigrations(ctx, db); err != nil {
			t.Fatal(err)
		}
	}
	for _, table := range []string{"supervision_configs", "workflow_execution_states", "supervision_jobs",
		"supervisor_decisions", "supervisor_decision_events", "supervision_operations", "supervision_commands"} {
		if !tableExists(t, db, table) {
			t.Fatalf("%s missing", table)
		}
	}
	var status string
	if err := db.QueryRow(`SELECT status FROM run_supervisions WHERE run_id = 'r1'`).Scan(&status); err != nil || status != "active" {
		t.Fatalf("existing activation changed: %q %v", status, err)
	}

	reject := func(what, query string) {
		t.Helper()
		if _, err := db.Exec(query); err == nil {
			t.Fatalf("%s accepted", what)
		}
	}
	accept := func(query string) {
		t.Helper()
		if _, err := db.Exec(query); err != nil {
			t.Fatal(err)
		}
	}
	reject("config with both chat and run", `INSERT INTO supervision_configs (id, chat_id, run_id, revision, schema_version, enabled, config, created_by)
		VALUES (gen_random_uuid(), 'c', 'r1', 1, 1, true, '{}', 'local')`)
	reject("config without owner", `INSERT INTO supervision_configs (id, revision, schema_version, enabled, config, created_by)
		VALUES (gen_random_uuid(), 1, 1, true, '{}', 'local')`)
	reject("zero revision", `INSERT INTO supervision_configs (id, chat_id, revision, schema_version, enabled, config, created_by)
		VALUES (gen_random_uuid(), 'c', 0, 1, true, '{}', 'local')`)
	reject("policy of a chat that does not exist", `INSERT INTO supervision_configs (id, chat_id, revision, schema_version, enabled, config, created_by)
		VALUES (gen_random_uuid(), 'no-such-chat', 1, 1, true, '{}', 'local')`)
	accept(`INSERT INTO supervision_configs (id, chat_id, revision, schema_version, enabled, config, created_by)
		VALUES ('00000000-0000-4000-8000-000000000001', 'c', 1, 1, true, '{}', 'local')`)
	reject("duplicate chat revision", `INSERT INTO supervision_configs (id, chat_id, revision, schema_version, enabled, config, created_by)
		VALUES (gen_random_uuid(), 'c', 1, 1, true, '{}', 'local')`)
	accept(`INSERT INTO supervision_configs (id, run_id, source_chat_id, source_revision, revision, schema_version, enabled, config, created_by)
		VALUES ('00000000-0000-4000-8000-000000000002', 'r1', 'c', 1, 1, 1, true, '{}', 'local')`)
	reject("second run snapshot", `INSERT INTO supervision_configs (id, run_id, revision, schema_version, enabled, config, created_by)
		VALUES (gen_random_uuid(), 'r1', 1, 1, true, '{}', 'local')`)

	reject("invalid execution status", `INSERT INTO workflow_execution_states (run_id, config_id, status)
		VALUES ('r1', '00000000-0000-4000-8000-000000000002', 'bogus')`)
	reject("negative retry count", `INSERT INTO workflow_execution_states (run_id, config_id, status, retry_count)
		VALUES ('r1', '00000000-0000-4000-8000-000000000002', 'running', -1)`)
	accept(`INSERT INTO workflow_execution_states (run_id, config_id, status)
		VALUES ('r1', '00000000-0000-4000-8000-000000000002', 'running')`)

	accept(`INSERT INTO supervision_jobs (id, run_id, step_id, kind, attempt_number, due_at, execution_revision)
		VALUES (gen_random_uuid(), 'r1', 's', 'retry', 1, NOW(), 1)`)
	reject("duplicate scheduled attempt", `INSERT INTO supervision_jobs (id, run_id, step_id, kind, attempt_number, due_at, execution_revision)
		VALUES (gen_random_uuid(), 'r1', 's', 'retry', 1, NOW(), 1)`)
	reject("invalid job kind", `INSERT INTO supervision_jobs (id, run_id, kind, due_at, execution_revision)
		VALUES (gen_random_uuid(), 'r1', 'shell', NOW(), 1)`)
	reject("invalid decision action", `INSERT INTO supervisor_decisions (id, run_id, source, action, explanation, outcome, actor)
		VALUES (gen_random_uuid(), 'r1', 'rule', 'merge', 'x', 'pending', 'supervisor')`)
	accept(`INSERT INTO supervision_commands (run_id, request_id, fingerprint, actor, command, accepted_revision, result)
		VALUES ('r1', 'req', 'f', 'local', 'stop', 2, '{}')`)
	reject("reused request id", `INSERT INTO supervision_commands (run_id, request_id, fingerprint, actor, command, accepted_revision, result)
		VALUES ('r1', 'req', 'g', 'local', 'stop', 3, '{}')`)

	// Updating or deleting a chat's policies never touches run snapshots.
	accept(`DELETE FROM supervision_configs WHERE chat_id = 'c'`)
	var snapshots int
	db.QueryRow(`SELECT COUNT(*) FROM supervision_configs WHERE run_id = 'r1'`).Scan(&snapshots)
	if snapshots != 1 {
		t.Fatalf("snapshots = %d", snapshots)
	}
	// Deleting the run deletes its execution records.
	accept(`DELETE FROM runs WHERE id = 'r1'`)
	var left int
	db.QueryRow(`SELECT (SELECT COUNT(*) FROM workflow_execution_states) + (SELECT COUNT(*) FROM supervision_jobs) +
		(SELECT COUNT(*) FROM supervision_commands) + (SELECT COUNT(*) FROM supervision_configs)`).Scan(&left)
	if left != 0 {
		t.Fatalf("%d rows left after deleting the run", left)
	}
}

func TestSupervisionMigrationsRollBackWithoutDataLoss(t *testing.T) {
	db := testSchemaDB(t)
	ctx := context.Background()
	if err := runMigrations(ctx, db); err != nil {
		t.Fatal(err)
	}
	if _, err := db.Exec(`INSERT INTO chats (id, provider, title, created, updated, data) VALUES ('c', 'claude', 't', NOW(), NOW(), '{}')`); err != nil {
		t.Fatal(err)
	}
	if _, err := db.Exec(`INSERT INTO supervision_configs (id, chat_id, revision, schema_version, enabled, config, created_by)
		VALUES (gen_random_uuid(), 'c', 1, 1, true, '{"enabled":true}', 'local')`); err != nil {
		t.Fatal(err)
	}
	if err := RollbackMigration(ctx, db, 4); err == nil {
		t.Fatal("rolled back version 4 while 5 to 8 are applied")
	}
	// The identity migrations (9 to 11) come off first.
	for _, version := range []int{11, 10, 9} {
		if err := RollbackMigration(ctx, db, version); err != nil {
			t.Fatalf("roll back %d: %v", version, err)
		}
	}
	// Rolling back version 8 drops the key older binaries cannot satisfy
	// (they store the policy before its chat).
	if err := RollbackMigration(ctx, db, 8); err != nil {
		t.Fatal(err)
	}
	if _, err := db.Exec(`INSERT INTO supervision_configs (id, chat_id, revision, schema_version, enabled, config, created_by)
		VALUES (gen_random_uuid(), 'written-before-its-chat', 1, 1, true, '{}', 'local')`); err != nil {
		t.Fatalf("version 7 schema refused a policy written before its chat: %v", err)
	}
	if _, err := db.Exec(`DELETE FROM supervision_configs WHERE chat_id = 'written-before-its-chat'`); err != nil {
		t.Fatal(err)
	}
	for _, version := range []int{7, 6, 5, 4} {
		if err := RollbackMigration(ctx, db, version); err != nil {
			t.Fatalf("roll back %d: %v", version, err)
		}
	}
	if !tableExists(t, db, "supervision_configs") || !tableExists(t, db, "supervisor_decisions") {
		t.Fatal("rollback dropped tables")
	}
	// Re-applying finds the data in place.
	if err := runMigrations(ctx, db); err != nil {
		t.Fatal(err)
	}
	var n int
	db.QueryRow(`SELECT COUNT(*) FROM supervision_configs`).Scan(&n)
	if n != 1 {
		t.Fatalf("configs after re-apply = %d", n)
	}
	// Purging needs each migration rolled back and its name.
	for _, version := range []int{11, 10, 9, 8, 7, 6, 5, 4} {
		if err := RollbackMigration(ctx, db, version); err != nil {
			t.Fatal(err)
		}
	}
	if err := PurgeMigrationData(ctx, db, 4, "yes"); err == nil {
		t.Fatal("purged without confirmation")
	}
	for version, name := range map[int]string{6: "supervision_audit", 5: "supervision_execution", 4: "supervision_policies"} {
		if err := PurgeMigrationData(ctx, db, version, name); err != nil {
			t.Fatalf("purge %d: %v", version, err)
		}
	}
	if tableExists(t, db, "supervision_configs") || tableExists(t, db, "supervision_jobs") || !tableExists(t, db, "run_supervisions") {
		t.Fatal("purge left the wrong tables")
	}
}

func TestDiagnosisJobMigration(t *testing.T) {
	db := testSchemaDB(t)
	ctx := context.Background()
	all := migrations
	migrations = all[:6]
	err := runMigrations(ctx, db)
	if err != nil {
		migrations = all
		t.Fatal(err)
	}
	if _, err := db.Exec(`INSERT INTO runs (id, created, data) VALUES ('r1', NOW(), '{}')`); err != nil {
		t.Fatal(err)
	}
	insert := `INSERT INTO supervision_jobs (id, run_id, kind, due_at, execution_revision) VALUES (gen_random_uuid(), 'r1', 'diagnose', NOW(), 1)`
	if _, err := db.Exec(insert); err == nil {
		t.Fatal("version 6 accepted a diagnose job")
	}
	migrations = all[:7]
	err = runMigrations(ctx, db)
	migrations = all
	if err != nil {
		t.Fatal(err)
	}
	if _, err := db.Exec(insert); err != nil {
		t.Fatalf("version 7 refused a diagnose job: %v", err)
	}
	if _, err := db.Exec(`INSERT INTO supervision_jobs (id, run_id, kind, due_at, execution_revision) VALUES (gen_random_uuid(), 'r1', 'shell', NOW(), 1)`); err == nil {
		t.Fatal("unknown job kind accepted")
	}
	// Rollback keeps the widened constraint and the job.
	if err := RollbackMigration(ctx, db, 7); err != nil {
		t.Fatal(err)
	}
	var n int
	db.QueryRow(`SELECT COUNT(*) FROM supervision_jobs WHERE kind = 'diagnose'`).Scan(&n)
	if n != 1 {
		t.Fatalf("diagnose jobs after rollback = %d", n)
	}
	if err := runMigrations(ctx, db); err != nil {
		t.Fatalf("re-apply: %v", err)
	}
}
