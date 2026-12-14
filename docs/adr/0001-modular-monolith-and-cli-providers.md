# ADR-0001: Modular Monolith, CLI Session Reuse & Additive Migrations

## Context
Refactoring `ai-workflow-runner` into **RunFoundry** requires supporting richer orchestration, multi-provider health, security hardening, and a Jenkins-inspired developer console while remaining lightweight and self-hosted.

## Decisions
1. **Modular Monolith over Microservices**: Keep all modules (Workflow, Engine, Runner, Provider, Run, Integration, Artifact, Chat, API) inside a single Go binary with an embedded Vue 3 SPA (`web/embed.go`). Zero extra brokers, containers, or orchestrators are required to self-host.
2. **Reuse Local CLI Sessions**: Built-in providers (`codex`, `claude`, `antigravity`) and `gh` execute through locally authenticated CLIs without storing or requiring API keys. Future providers (`gemini-cli`, `opencode`, `local-llm`, `shell`) plug into the same `Provider` + `ProviderDescriptor` registry contract.
3. **Per-Provider Concurrency Caps**: Enforce per-provider buffered-channel semaphores in `Runner` (`ProviderLimiter`) alongside the global `-max-parallel` cap so rate-limited providers cannot starve other providers.
4. **Additive Versioned Migrations**: Use transactional `schema_migrations` with `IF NOT EXISTS` and JSONB backfill so existing `ai-workflow-runner` databases upgrade in place with zero data loss.
5. **Localhost-First Security**: Bind to `127.0.0.1` by default; require explicit `-bind` opt-in for network exposure; provide constant-time bearer auth (`RUNFOUNDRY_AUTH_TOKEN`) and regex secret redaction (`RedactSecrets`).
