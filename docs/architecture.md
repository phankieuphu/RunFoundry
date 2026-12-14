# RunFoundry System Architecture

> **RunFoundry** — *Jenkins for the AI agent era.*

RunFoundry is a **modular monolith** written in Go with an embedded Vue 3 SPA and PostgreSQL storage, compiled into a single self-hosted binary (`bin/runfoundry`).

## System Architecture Diagram

```mermaid
flowchart TB
    UI["Vue 3 SPA (Embedded via web/embed.go)<br/>Dashboard · Workflows · Runs · Agents · Providers · Integrations · Artifacts · Chat · Settings"]
    API["HTTP API & SSE Layer<br/>Auth Middleware · Host & CSRF Guard · REST + Live Events"]

    subgraph Core["RunFoundry Modular Monolith (internal/)"]
        WF["Workflow Module<br/>YAML · Validation · Snapshots"]
        ENG["Orchestration Engine<br/>DAG · Conditions · Retries · Parallelism"]
        RUN["Run Module<br/>Lifecycle · Streaming · Recovery"]
        RNR["Runner Module<br/>Per-Provider Concurrency · Timeouts · Redaction"]
        PRV["Provider Module<br/>Codex · Claude · Antigravity · Extension Catalog"]
        INT["Integration Module<br/>GitHub CLI · Jira Cloud · Webhooks (Planned)"]
        ART["Artifact Module<br/>Markdown Exports & Outputs"]
        CHT["Chat Module<br/>Multi-Provider Conversations"]
    end

    PG[("PostgreSQL<br/>Versioned Migrations · live/demo Schemas")]
    CLI["Local CLIs & External APIs<br/>codex · claude · antigravity · gh · Jira"]

    UI <--> API
    API --> WF & RUN & PRV & INT & ART & CHT
    RUN --> ENG --> RNR
    RNR --> PRV --> CLI
    RNR --> INT --> CLI
    RUN --> ART
    WF & RUN & CHT --> PG
```

## Database ERD

```mermaid
erDiagram
    SCHEMA_MIGRATIONS {
        int version PK
        text name
        timestamptz applied_at
    }
    RUNS {
        text id PK
        text workflow_id
        text state
        timestamptz created
        jsonb data
    }
    ATTEMPTS {
        text run_id PK,FK
        int sequence PK
        jsonb data
    }
    APPROVALS {
        text id PK
        text run_id FK
        text step_id
        text status
        text decided_by
        text comment
        timestamptz created_at
        timestamptz decided_at
    }
    ARTIFACTS {
        text id PK
        text run_id FK
        text step_id
        text name
        text content_type
        bigint size_bytes
        text storage_path
        timestamptz created_at
    }
    AUDIT_LOGS {
        bigserial id PK
        text run_id FK
        text actor
        text action
        jsonb metadata
        timestamptz created_at
    }
    CHATS {
        text id PK
        text provider
        text title
        timestamptz created
        timestamptz updated
        jsonb data
    }

    RUNS ||--o{ ATTEMPTS : has
    RUNS ||--o{ APPROVALS : gates
    RUNS ||--o{ ARTIFACTS : produces
    RUNS ||--o{ AUDIT_LOGS : records
```

## Workflow Execution Sequence

```mermaid
sequenceDiagram
    actor User
    participant API as HTTP API / SSE
    participant Run as RunService
    participant Runner as Runner + ProviderLimiter
    participant Provider as CLI Provider / Integration
    participant DB as PostgreSQL

    User->>API: POST /api/runs
    API->>Run: Start(definition snapshot, brief, workspace)
    Run->>DB: Save run snapshot + initial state
    Run-->>API: 201 Created { id }
    API-->>User: SSE /api/runs/{id}/events

    loop Ready DAG Steps
        Run->>Runner: StreamStep(ctx, provider, prompt, onText)
        Runner->>Runner: Acquire per-provider concurrency slot
        Runner->>Provider: Execute local CLI / integration
        Provider-->>Runner: Streaming chunks
        Runner-->>API: Live text events
        Provider-->>Runner: Final output or error
        Runner->>DB: Persist attempt + logs + timing
    end
    Run->>DB: Mark run succeeded / failed / canceled
    API-->>User: Final state event
```
