---
name: runfoundry-dev
description: Change RunFoundry's own code (Go hexagonal backend in internal/, Vue 3 UI in web/) - where things live, how to build, test and verify, and the repo's rules. Use before implementing a feature or fixing a bug in this repository.
---

# Developing RunFoundry

Go 1.27 module `runfoundry`, hexagonal layout. Vue 3 + Vite UI embedded with `go:embed`. Postgres
database `runfoundry` (schemas `live` and `demo`). See `README.md` → "Code layout".

## Where to change what

| Change | Files |
| --- | --- |
| Run scheduling, retries, Continue, sessions, estimates, titles | `internal/domain/services/run.go`, `title.go`; contracts in `internal/domain/ports/` |
| Workflow schema (new step field) | `internal/domain/entity/definition.go`, stored copy in `internal/adapters/database/models/run_models.go` + `internal/adapters/repository/run.go`, API JSON in `internal/adapters/http/handler/workflows.go`, UI types in `web/src/api/client.ts`, editor `web/src/components/WorkflowEditor.vue`, YAML builder `web/src/views/CatalogView.vue` |
| A provider CLI's flags, stream decoding, session resume | `internal/adapters/aiprovider/cli.go`; catalog in `registry.go` |
| HTTP routes | `internal/adapters/http/handler/handler.go` (+ `api.go`, `events.go`, …) |
| Library (skills, scripts) | `internal/domain/entity/library.go`, `ports/library.go`, `services/tools.go` (validation, writing the tools folder, prompt text), `adapters/library/files.go`, CLI flags in `aiprovider/cli.go` `withTools`, `handler/library.go`, `web/src/views/LibraryView.vue` |
| Run page | `web/src/views/RunView.vue`, `web/src/components/StepList.vue` |
| Wiring, flags | `internal/application/application.go`, `config/config.go`, `Makefile` |

The domain must not import adapters. New behaviour goes behind a port with a fake in the tests.

## Verify every change

```bash
gofmt -l $(git diff --name-only -- '*.go')   # format only the files you changed
go build ./... && go vet ./...
go test -race ./... -count=1 -timeout 300s
make web-build                               # vue-tsc type check + vite build (the UI is embedded)
```

- Service tests use fakes: `providerFunc`, `memoryRuns`, `newTestRunService`, `newRetryService`,
  and `waitRun(t, service, id, cond)`. `needs` is a pointer. Use `needs()` / `needs("a")` from
  the tests, because a nil `needs` means "after the previous step", not parallel.
- A test whose provider blocks on a channel must release it in `t.Cleanup` (registered after
  the service). Otherwise `service.Close()` waits forever.
- `RunService` holds `s.mu` while scheduling. Never send on a channel the execute loop reads
  while holding `s.mu`. Unlock first, as `RetryStep` does for a running run.
- Check a change in the real app with `make run` (demo) or ask the user to restart
  `make run-live`. Run operations are in the `runfoundry-runs` skill (`scripts/rf`).

## Repo rules (AGENTS.md)

- `main`, `master` and `develop` are protected: no force-push, no deleting, changes go through a
  feature branch and a PR (`master` is the base).
- Keep the user's uncommitted changes. Never reformat or rewrite files you did not change, such
  as the import order in `internal/adapters/yaml/load.go`.
- Commit or push only when the user asks.
- Update `README.md` when behaviour, flags, API routes or the workflow schema change. The
  README documents the product, so keep it in sync.
