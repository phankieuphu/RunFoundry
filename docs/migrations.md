# Database Migration & Recovery Guide

RunFoundry uses PostgreSQL with schema isolation (`demo` vs. `live`), a schema-scoped advisory lock (`runfoundry:<schema>`), and **versioned transactional migrations** in `internal/adapters/database/provider/migrations.go`.

## Migration Versions

| Version | Name | Changes |
|---|---|---|
| `1` | `baseline_runs_attempts_chats` | Creates `runs`, `attempts` (with `ON DELETE CASCADE` FK to `runs`), `chats`, and descending time indexes if not already present. |
| `2` | `runfoundry_indexed_columns_and_platform_tables` | Non-destructively adds `workflow_id` and `state` columns + composite indexes to `runs`, backfills from existing JSONB `data`, and creates `approvals`, `artifacts`, and `audit_logs` tables. |
| `3` | `model_preferences_and_run_supervision` | Creates `user_model_preferences` (one model per principal) and `run_supervisions` (one session per run, `ON DELETE CASCADE` to `runs`, status and revision checks) plus the partial `run_supervisions_recovery_idx` on open sessions. Runs gain optional `SelectedModelID` and `EffectiveModels` JSONB fields; older runs simply lack them, so there is no backfill. |
| `4` | `supervision_policies` | Creates `supervision_configs`: chat policy revisions (`chat_id`, unique per revision) and the immutable snapshot each supervised run executes with (`run_id`, unique, `ON DELETE CASCADE` to `runs`). `chat_id` has no foreign key: the policy is written before its chat, so a failed chat save leaves an unreachable policy rather than a chat without one. Snapshots never reference chats, so no chat change affects them. |
| `5` | `supervision_execution` | Creates `workflow_execution_states` (one per supervised run: status, checkpoint JSONB, counters, revision for optimistic concurrency, deadline, intervention and worker lease) and `supervision_jobs` (durable retries, rechecks and deadlines with leases; one pending retry per logical attempt). |
| `6` | `supervision_audit` | Creates `supervisor_decisions` (with the `(run_id, created_at DESC, id DESC)` history index), the append-only `supervisor_decision_events`, `supervision_operations` (one per logical external write) and `supervision_commands` (request ID deduplication). |
| `7` | `supervision_diagnosis_jobs` | Widens the `supervision_jobs` kind check to accept `diagnose` (AI-assisted diagnosis runs as a durable job). |
| `8` | `supervision_chat_policy_foreign_key` | Adds a `NOT VALID` foreign key from chat policies to `chats` (`ON DELETE CASCADE`). |
| `9` | `identity_accounts` | Creates `users` (fixed role and status checks, lower-case unique usernames, `auth_version` and `revision`) and `user_credentials` (Argon2id hash, failure count, lock). |
| `10` | `identity_sessions` | Creates `user_sessions`, `personal_access_tokens` (JSONB scopes) and `identity_setup_tokens` (single-use setup and reset secrets). Only SHA-256 digests of secrets are stored, each with a unique index. |
| `11` | `identity_audit` | Creates the append-only `security_audit_events` (a trigger refuses updates and deletes) with history, actor and resource indexes, and adds `supervisor_decisions.actor_snapshot`, `supervisor_decisions.initiated_by` and `workflow_execution_states.initiated_by`. Existing actors are kept as they are (`local`, `token:…`); nothing is backfilled. |

### Rolling back version 3

Version 3 is additive, so the usual rollback is to run the previous binary and keep the tables: older versions ignore them and the extra JSONB fields. Note that an older binary rewrites a run's JSONB without `SelectedModelID`/`EffectiveModels` when it saves that run again (for example on Retry), so those snapshots are lost for runs touched after a downgrade.

`provider.RollbackMigration(ctx, db, 3)` (from a maintenance program) only unrecords version 3, when it is the newest applied migration: it never deletes data. The tables and their rows stay, and upgrading again re-applies version 3 idempotently and finds the saved preferences and supervision sessions in place.

Deleting the data is a separate, explicit administrative operation: `provider.PurgeMigrationData(ctx, db, 3, "model_preferences_and_run_supervision")` drops `user_model_preferences` and `run_supervisions`. It refuses unless version 3 is rolled back first and the migration's name is passed as confirmation, and it cannot be undone (take a backup first).

### Rolling back versions 4–7 (supervise mode)

They are additive; existing runs, chats and activation sessions (`run_supervisions`) are untouched. To downgrade, first set `RUNFOUNDRY_SUPERVISE_MODE=off` and restart, so no new supervised work starts while paused and scheduled executions stay stored, then run the older binary. `RollbackMigration` unrecords them newest first (7, 6, 5, then 4; rolling back 7 keeps the wider constraint, which older binaries ignore) without deleting data; upgrading again re-applies them and finds the data in place. `PurgeMigrationData(ctx, db, 6, "supervision_audit")`, then `5` (`supervision_execution`) and `4` (`supervision_policies`), drops the tables after a rollback; it cannot be undone.

### Rolling back versions 9–11 (individual identities)

They are additive and are applied whatever the authentication mode, so a deployment keeps its legacy mode until `-auth-mode multi_user` is set. To downgrade, start the current binary without multi-user mode first (scheduled supervised work keeps running on legacy authority), then run the older binary. `RollbackMigration` unrecords 11, 10, then 9 without deleting data (older binaries ignore the extra columns and tables). `PurgeMigrationData` with `identity_audit`, `identity_sessions` and `identity_accounts` drops them after a rollback; purging `identity_audit` also drops the attribution columns. Purging cannot be undone, and destroys the security audit: export it first.

## Upgrading from `ai-workflow-runner`
1. **Existing Database Compatibility**: Point `RUNFOUNDRY_DATABASE_URL` (or `DATABASE_URL`) at your existing `ai_workflow_runner` database, or create a new `runfoundry` database (`make db-create`).
2. **Automatic Safe Upgrade**: On startup, RunFoundry ensures `schema_migrations` exists and applies any unapplied migrations inside transactions. All existing `runs`, `attempts`, and `chats` rows are preserved untouched.
3. **Config & Run Folder Continuity**: RunFoundry automatically checks `~/.config/runfoundry/workflow-edits` and `~/runfoundry/runs` first, and transparently falls back to `~/.config/ai-workflow-runner/workflow-edits` and `~/ai-workflow-runner/runs` if legacy data exists.

## Backup & Recovery
```bash
# Backup before upgrading
pg_dump "$DATABASE_URL" > runfoundry-backup.sql

# Restore if needed
psql "$DATABASE_URL" < runfoundry-backup.sql
```
