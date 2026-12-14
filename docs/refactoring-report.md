# RunFoundry Refactoring Report & Roadmap

## Before vs. After Architecture Comparison

| Area | Before (`ai-workflow-runner`) | After (`RunFoundry`) |
|---|---|---|
| **Identity & Binary** | `ai-workflow-runner` module & binary | `runfoundry` module & single binary with legacy path/env compatibility |
| **Domain Cleanliness** | Contained dead `StateryService` panic stubs | Dead stubs removed; explicit `ExecutionMode`, `When`, `Approval` modeled cleanly |
| **Provider Layer** | Static map of 3 CLIs | Unified `ProviderDescriptor` + `CheckCatalog` + per-provider concurrency limiter + planned extension catalog |
| **Database** | Unversioned inline DDL, JSONB-only | Transactional `schema_migrations`, indexed `workflow_id`/`state` columns, `approvals`, `artifacts`, `audit_logs` tables |
| **Security** | Loopback-only, no auth, no log redaction | Configurable `-bind`, constant-time Bearer auth (`RUNFOUNDRY_AUTH_TOKEN`), `RedactSecrets` utility |
| **Frontend Console** | Chat + Workflows only | Full RunFoundry navigation: Dashboard, Chat, Workflows, Runs, Agents, Providers, Integrations, Artifacts, Settings |

## Performance & Reliability Assessment
- **Single-Binary Footprint**: Embedded Vite production bundle builds in ~220ms with lazy-loaded route chunks per console view (`DashboardView`, `RunsView`, `AgentsView`, `ProvidersView`, `IntegrationsView`, `ArtifactsView`).
- **Concurrency Safety**: `ProviderLimiter` adds O(1) channel-based backpressure per provider with zero polling and full `context.Context` cancellation support.
- **Zero Regressions**: Existing workflows, runs, attempts, chats, SSE streaming, drag-and-drop workflow editor, and GitHub/Jira integrations are preserved.

## Development Roadmap

### Implemented
- Declarative YAML workflows (sequential, DAG parallel `needs`, nested `uses`, retries, timeouts, drag-and-drop visual editor).
- Live streaming outputs, SSE updates, rich Markdown/code/media rendering, retry & continue partial output.
- Local CLI providers (`codex`, `claude`, `antigravity`) with live health checks and per-provider concurrency caps.
- GitHub CLI & Jira Cloud integrations (with dry-run demo mode).
- Versioned PostgreSQL migrations, configurable Bearer auth, secret redaction helper, and full RunFoundry console UI.

### Planned Next
- Runtime enforcement of `approval: true` human approval gates (`awaiting_approval` state + approve/reject UI controls).
- Runtime evaluation of `when` step conditions inside `RunService` DAG loop.
- **Agentic execution mode** (LLM orchestrator with bounded step budgets and tool allowlists).
- **Scheduler & Webhooks** (cron schedules and inbound GitHub/Jira webhook triggers).
- **Additional Providers**: Gemini CLI, OpenCode, Local LLMs (Ollama/vLLM), and sandboxed Shell steps.
