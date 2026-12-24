# Database Migration & Recovery Guide

RunFoundry uses PostgreSQL with schema isolation (`demo` vs. `live`), a schema-scoped advisory lock (`runfoundry:<schema>`), and **versioned transactional migrations** in `internal/adapters/database/provider/migrations.go`.

## Migration Versions

| Version | Name | Changes |
|---|---|---|
| `1` | `baseline_runs_attempts_chats` | Creates `runs`, `attempts` (with `ON DELETE CASCADE` FK to `runs`), `chats`, and descending time indexes if not already present. |
| `2` | `runfoundry_indexed_columns_and_platform_tables` | Non-destructively adds `workflow_id` and `state` columns + composite indexes to `runs`, backfills from existing JSONB `data`, and creates `approvals`, `artifacts`, and `audit_logs` tables. |
| `3` | `model_preferences_and_run_supervision` | Creates `user_model_preferences` (one model per principal) and `run_supervisions` (one session per run, `ON DELETE CASCADE` to `runs`, status and revision checks) plus the partial `run_supervisions_recovery_idx` on open sessions. Runs gain optional `SelectedModelID` and `EffectiveModels` JSONB fields; older runs simply lack them, so there is no backfill. |

### Rolling back version 3

Version 3 is additive, so the usual rollback is to run the previous binary and keep the tables: older versions ignore them and the extra JSONB fields. Note that an older binary rewrites a run's JSONB without `SelectedModelID`/`EffectiveModels` when it saves that run again (for example on Retry), so those snapshots are lost for runs touched after a downgrade.

To remove the schema changes entirely, call `provider.RollbackMigration(ctx, db, 3)` from a maintenance program (or run its `down` SQL by hand and delete version 3 from `schema_migrations`). It only reverses the newest applied migration and deletes all saved model preferences and supervision sessions.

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
