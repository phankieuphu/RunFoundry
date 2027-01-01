# RunFoundry

> **Jenkins for the AI agent era.**

[![Release](https://img.shields.io/github/v/release/phankieuphu/RunFoundry?color=3b82f6&label=release)](https://github.com/phankieuphu/RunFoundry/releases/latest)
[![Homebrew](https://img.shields.io/badge/homebrew-phankieuphu%2Ftap%2Frunfoundry-fbb040?logo=homebrew&logoColor=white)](#install-via-homebrew-macos--linux)
[![Go](https://img.shields.io/badge/Go-1.27+-00ADD8?logo=go&logoColor=white)](#build-from-source)
[![Vue 3](https://img.shields.io/badge/Vue-3-4FC08D?logo=vuedotjs&logoColor=white)](#web-ui-vue)

A lightweight, self-hosted AI automation and orchestration platform built with Go, Vue 3, and PostgreSQL. Define declarative YAML workflows, attach local files directly as prompts, execute sequential and DAG-based parallel steps using your locally signed-in AI CLIs (Claude Code, Codex, Antigravity), integrate with GitHub, Jira, and Signal, and inspect live animated DAGs, streaming logs, runs, and downloadable artifacts — all in a single standalone binary.

## Demo

![RunFoundry live demo — attach an RFC file as prompt, execute a 4-stage parallel DAG across Claude, Codex, and Antigravity, and inspect live streaming output](docs/assets/runfoundry-demo.gif)

> **Full 720p HD video:** [docs/assets/runfoundry-demo.mp4](docs/assets/runfoundry-demo.mp4) · **Live DAG screenshot:** [docs/assets/demo-live-dag.png](docs/assets/demo-live-dag.png)

### Documentation
- [System Architecture, ERD & Execution Sequence](docs/architecture.md)
- [HTTP & SSE API Reference](docs/api.md)
- [Database Migrations & Recovery Guide](docs/migrations.md)
- [Local Installation & Self-Hosted Deployment](docs/deployment.md)
- [Technical Decision Records (ADR-0001)](docs/adr/0001-modular-monolith-and-cli-providers.md)
- [Refactoring Report & Roadmap](docs/refactoring-report.md)

> **Status (`v1.0.0`).** Shipped today: one-command Homebrew install (`brew install phankieuphu/tap/runfoundry`) and prebuilt macOS/Linux binaries, RunFoundry console (Dashboard, Chat & Prompt Run, Workflows, Runs, Library, Agents, Providers, Integrations, Artifacts, Settings), **live animated DAG pipeline & split-pane run inspector**, **attach local files (`.md`, `.txt`, `.yaml`, code) as prompts or workflow briefs** via picker or drag-and-drop, 1-click **AI Quick-Install Prompt** on `/providers`, declarative YAML workflows (bundled + editable with drag-and-drop & AI drafting chat), DAG parallel steps, nested workflows (`uses`), step status contract & run supervisor, multi-account provider profiles, reusable Skills & Scripts library, GitHub, Jira, and Signal steps, workspace folders, per-step model/effort/retries, per-provider concurrency caps, pause/resume & session continuation, live SSE streaming, versioned PostgreSQL migrations, and optional Bearer token auth (`RUNFOUNDRY_AUTH_TOKEN`). **Planned:** runtime approval gates, conditional `when` step execution, Agentic orchestrator mode, cron/webhook scheduler, and additional providers (Gemini CLI, OpenCode, Local LLMs, Shell).

## Contents

- [Quick start](#quick-start)
- [Concepts](#concepts)
- [How a run works](#how-a-run-works)
- [Running several runs at once](#running-several-runs-at-once-planned)
- [System architecture](#system-architecture)
- [Web UI (Vue)](#web-ui-vue)
- [HTTP API](#http-api)
- [Live updates (SSE)](#live-updates-sse)
- [The orchestrator agent](#the-orchestrator-agent-planned)
- [Configuring a workflow](#configuring-a-workflow)
- [Data model](#data-model)
- [Code layout](#code-layout)
- [Roadmap](#roadmap)
- [Decisions](#decisions)

## Quick start

### Install via Homebrew (macOS & Linux)

Requires PostgreSQL 15+ running locally (no Go or Node.js required — the Vue 3 UI and bundled workflows are embedded inside the single binary).

```sh
brew install phankieuphu/tap/runfoundry
createdb runfoundry              # create the local Postgres database once
runfoundry -check-providers      # verify installed & signed-in AI CLIs
runfoundry                       # background service at http://127.0.0.1:7340: live, FULL ACCESS
runfoundry status                # URL, PID, mode and access
runfoundry stop
```

`runfoundry` (the same as `runfoundry start` or `runfoundry -live -full-access`) starts a detached background service with your signed-in AI CLIs and **full access**: agents can edit files and run commands without a sandbox (see [Full access](#full-access-agents-can-write-and-run-commands)). Use `runfoundry restart --no-full-access` for read-only agents and `runfoundry restart -live=false` for demo mode with sample answers. See [Running RunFoundry as a service](#running-runfoundry-as-a-service).

Prebuilt `.tar.gz` binaries for macOS (`arm64` / `amd64`) and Linux (`arm64` / `amd64`) are also available on the [GitHub Releases](https://github.com/phankieuphu/RunFoundry/releases) page.

### Quick install required CLIs with an AI assistant

Copy and paste this prompt into **Claude Code, Codex, Antigravity, Cursor, or ChatGPT** (also available with 1-click copy on the `/providers` page):

````text
Help me quick-install and verify RunFoundry and the local CLIs it needs on my machine.

1. Detect my OS, architecture, shell, and available package managers (brew, npm, apt, winget, etc.).
2. Check which of the tools below are already installed and authenticated — skip anything already working:
   - RunFoundry (`runfoundry -h` — install via `brew install phankieuphu/tap/runfoundry`, or build from source with Go 1.27+ and Node.js 22+)
   - PostgreSQL 15+ (`psql --version`, running locally with a `runfoundry` database via `createdb runfoundry`)
   - Claude Code CLI (`claude` — `npm install -g @anthropic-ai/claude-code`, then run `claude` to sign in)
   - OpenAI Codex CLI (`codex` — `npm install -g @openai/codex`, then run `codex login`)
   - Google Antigravity CLI (`agy` — https://antigravity.google, then run `agy auth login`)
   - GitHub CLI (`gh` — optional, for GitHub workflow steps; `gh auth status`)
3. Install only the missing CLIs using safe, standard commands (ask before any `sudo` or destructive change).
4. Pause and give me the exact login command for any CLI that needs interactive browser sign-in.
5. Run `runfoundry -check-providers` (or `make check-providers`) and print a clean status table. Do not ask me to paste API keys — RunFoundry reuses local CLI sessions.
6. Optional — Signal notifications (`signal-cli`, for `provider: signal` steps). First ask me whether I want Signal; if I say no, skip this step entirely. If yes:
   - Install it if missing: `brew install signal-cli` on macOS (it needs Java 21+), otherwise a release from https://github.com/AsamK/signal-cli/releases. Verify with `signal-cli --version`.
   - Ask whether to link it to my existing Signal account as a new device (simplest; messages to my own number land in Note to Self) or to register a separate number (needs SMS and a captcha).
   - To link: run `signal-cli link -n RunFoundry`, turn the `sgnl://` link it prints into a QR code (`qrencode -t ANSIUTF8 '<link>'`), and tell me to scan it in Signal → Settings → Linked devices. It expires in a few minutes: if it times out, make a new one.
   - Start the daemon on a free local port: `signal-cli -a <my number> daemon --http=127.0.0.1:8080` (pick another port if 8080 is taken) and check that `curl http://127.0.0.1:8080/api/v1/check` answers 200.
   - Tell me to restart RunFoundry with `SIGNAL_CLI_URL=http://127.0.0.1:<port> SIGNAL_CLI_ACCOUNT=<my number>`. Do not send a test message without asking me.
````

### Build from source

Requirements: Go 1.27+, Postgres 15+ running locally. To use real providers, install their CLIs and sign in to them. Node.js 22+ is needed only to build or develop the web UI; the finished binary contains the UI and does not need Node.

```sh
make db-create        # create the runfoundry database once (or set DATABASE_URL / RUNFOUNDRY_DATABASE_URL)
make build            # build embedded UI + standalone ./bin/runfoundry binary
make run              # demo mode, sample responses, http://127.0.0.1:7340 (in the foreground)
make check-providers  # see which CLIs are installed and signed in
make run-live         # use the real CLIs, with full access (see Full access)
make run-live-readonly  # real CLIs, read-only sandbox
```

The `make run*` targets run `runfoundry start --foreground`, attached to the terminal; Ctrl+C stops them.

Working on the web UI:

```sh
make run              # terminal 1: Go API on :7340
make web-dev          # terminal 2: Vite dev server with hot reload on :5173
make build            # builds the UI, then the single Go binary with the UI inside
```

| Setting | How to set it | Default |
|---|---|---|
| Database | `-db` flag, `RUNFOUNDRY_DATABASE_URL` or `DATABASE_URL` | `postgres://localhost:5432/runfoundry?sslmode=disable` |
| Port | `-port` / `make run PORT=7341` | `7340` |
| Workflow files | `-workflows ./workflows` / `make run-dev` | workflows bundled into the binary |
| Real providers | `-live` / `-live=false` / `RUNFOUNDRY_LIVE` | `runfoundry start`: live; `make run`: demo providers with sample answers |
| Agent permissions | `-full-access` (needs live) / `--no-full-access` / `RUNFOUNDRY_FULL_ACCESS`; `make run-live` sets it, `make run-live-readonly` doesn't | `runfoundry start`: full access; `-provider`: read-only (see [Full access](#full-access-agents-can-write-and-run-commands)) |
| Parallel steps per run | `-max-parallel` | `4` |

Flags beat the environment, which beats the settings of the previous background start, which beat the defaults. Demo and live runs are stored in separate schemas, `demo` and `live`. Run `make help` to list all targets. The **Run and Debug** panel in VS Code has the same launch modes.

### Running RunFoundry as a service

```sh
runfoundry                          # = runfoundry start: detached background service, live, full access
runfoundry start --no-full-access   # read-only agents (also -full-access=false or RUNFOUNDRY_FULL_ACCESS=false)
runfoundry start -live=false        # demo mode; full access is off
runfoundry start --foreground       # attached to this terminal; Ctrl+C stops it
runfoundry restart [flags]          # stop, then start with the previous settings plus the flags given
runfoundry status                   # running / stopped / unhealthy, URL, PID, mode, full access (exit 0 running, 3 stopped)
runfoundry logs [-n 100] [--follow] # the service's redacted log; Ctrl+C stops following, not the service
runfoundry open [-url URL]          # print a sign-in link for your browser (valid 10 minutes)
runfoundry update [--check] [--version vX.Y.Z] [--force] [--no-restart]
                                    # update via Homebrew or GitHub Releases (SHA-256 verified) and restart
runfoundry stop                     # graceful shutdown (-stop-timeout 30s); running steps are saved as interrupted
```

- **Detached.** `start` launches the service in a new session with no terminal, waits until it listens (`-ready-timeout`, 15 s), prints its URL, mode and access, and returns. Ctrl+C in that terminal, or closing it, does not stop the service. `-provider` and `-check-providers` still run in the foreground.
- **One instance per user.** An exclusive OS lock in the state directory decides which process is the service; a second `start` reports the running one (and fails when its access settings differ from the requested ones). `start`, `stop` and `restart` are serialized. Separate instances need separate `RUNFOUNDRY_STATE_DIR`s.
- **Settings survive restarts.** Every setting not given again (live, full access, bind, port, workflows, max-parallel, timeout) is taken from the previous background start, so `restart` after `--no-full-access` stays read-only. Secrets (`-auth-token`, `-db`) are never saved; they reach the service through a private pipe, not its command line or environment. Only non-secret markers are saved (that a token was required, and a one-way fingerprint of the database URL), so `start`/`restart` refuse, before stopping anything, to quietly drop the token or switch databases: give them again (or `-auth-token ""` / `-db` to change them deliberately). When `service-config.json` cannot be read, `start`/`restart` refuse rather than fall back to the full-access default, unless `-live` and `-full-access`/`--no-full-access` are given explicitly.
- **Signing in.** Without `-auth-token`, the browser of the OS user who runs RunFoundry signs in with a link from `runfoundry open` (also printed by `start`). The link is signed with a key in the owner-only file `~/.config/runfoundry/local-session.key` (`$RUNFOUNDRY_SESSION_KEY_FILE`; on macOS under `~/Library/Application Support/runfoundry`), works for 10 minutes and sets an HttpOnly, SameSite=Strict cookie for 30 days. Saving model preferences and Supervise Run need it (`401 UNAUTHORIZED` otherwise); other users of the machine, scripts and web pages cannot get it. With `-auth-token`, the token holder is the one principal instead.
- **State directory** (mode `0700`): `~/Library/Application Support/RunFoundry` on macOS, `$XDG_STATE_HOME/runfoundry` or `~/.local/state/runfoundry` on Linux, or `$RUNFOUNDRY_STATE_DIR`. It holds `service.lock`, `service.json` (PID, instance ID, start time, address, live, full access; no secrets), `service-config.json`, the owner-only `control.sock` with its secret, and `logs/` (`runfoundry.log`, rotated at 10 MB, 5 kept, `0600`; authorization headers, tokens, keys and URL passwords are redacted; `crash.log` holds output written outside the log).
- **Stopping is safe.** `stop` asks the instance over its authenticated control socket and waits for the lock to be released; it never kills a process found through a stored PID. Metadata left by a crash is cleaned up by the next `status`, `stop` or `start`.
- **Full access needs a token off loopback.** With full access RunFoundry refuses to bind to a non-loopback address unless `-auth-token` or `RUNFOUNDRY_AUTH_TOKEN` is set (or multi-user mode is on).
- **Individual accounts (multi-user mode).** `-auth-mode multi_user` (or `RUNFOUNDRY_AUTH_MODE=multi_user`; saved for restarts) replaces the local sign-in link and the shared token with individual accounts, which grant nothing in that mode. Without the setting, the legacy mode is chosen as before (`shared_token` with a token, else `local`), and everyone keeps full access. Roles are fixed and instance-wide: **viewer** (inspect runs, supervision and policies), **operator** (also start runs with saved policies, stop, retry, resume, continue past optional failures, resolve routine interventions), **supervisor** (also create and change supervision policies and workflows, authorize corrective actions and take over executions whose initiator lost authority) and **admin** (also manage users, roles, sessions, provider profiles and read the security audit). Nobody can bypass GitHub protections or the supervision safety guard.
  - Bootstrap the first administrator locally, then start: `runfoundry users bootstrap-admin -username NAME [-display-name N] [-email E] [-db URL] [-live=false]` asks for the password (at least 15 characters; on a pipe it reads one line) and refuses once an active administrator exists. Lockout recovery: `runfoundry users recover-admin -username NAME` makes the account an active administrator, revokes its sessions and tokens and prints a one-time reset secret (30 minutes). Both work while RunFoundry runs.
  - Administrators provision accounts (pending, with a one-time setup secret valid 30 minutes) and reset passwords; users set their password at `POST /api/auth/setup` / `reset`. Passwords are Argon2id-hashed. Sessions are HttpOnly, SameSite=Strict cookies (Secure for remote clients, so serve remote deployments over HTTPS), end after 30 minutes idle (`RUNFOUNDRY_SESSION_IDLE_TIMEOUT`) or 12 hours (`RUNFOUNDRY_SESSION_MAX_LIFETIME`), and browser mutations need the `X-CSRF-Token` from sign-in. Five wrong passwords lock an account for a minute, doubling up to 15; sources and usernames are throttled too (`429 AUTH_RATE_LIMITED`).
  - Personal access tokens (`Authorization: Bearer rfp_...`) carry a subset of the owner's permissions, expire within 90 days and narrow at once when the owner's role does; disabling an account or resetting its password revokes its sessions and tokens.
  - Every route has a permission (deny by default); supervision commands are checked against the execution's current state, and `allowedCommands` lists only what the caller may send. Scheduled retries run on their initiator's authority: when that person is disabled or demoted, the execution pauses with an `authorization_revoked` intervention that a supervisor resolves by taking responsibility. When identity data cannot be read, requests fail with `503 AUTH_UNAVAILABLE` and scheduled work waits; RunFoundry never falls back to the legacy credentials.
  - Sign-ins, account and token changes, supervision commands and every denial are written to the append-only `security_audit_events` table (`GET /api/security/audit`); decisions in a run's history name the person who made them as they were then.
- Linux and macOS only. A standalone service does not start again after a reboot or a crash; install it natively (below) for that.

#### Native systemd / launchd service

```sh
runfoundry service install [--at-login] [--no-full-access | --full-access] [-live=false] [-bind ..] [-port ..] [-workflows ..] [-max-parallel ..]
runfoundry service enable | disable  # start at login on / off; the running or stopped state is kept
runfoundry service status            # manager, registration, status, health, login, recovery, access, URL, PID
runfoundry service uninstall         # stop and remove the registration; settings, secrets, logs and data stay
```

- **Per user, no root.** Linux gets the systemd user unit `~/.config/systemd/user/runfoundry.service` (`Restart=on-failure`, 5 s delay, at most 5 starts in 10 minutes; `enable` links it to `default.target`). macOS gets the LaunchAgent `com.runfoundry.agent` in the GUI domain (`KeepAlive` on unsuccessful exit, 10 s throttle); its plist is in `~/Library/LaunchAgents` only while starting at login is enabled, otherwise in `launchd/` in the state directory. Install from a login session. Linux boot startup works only where an administrator already enabled lingering; RunFoundry never changes it.
- **Verified, idempotent, reversible.** `install` checks the settings, the secrets file and the binary, refuses to take over a running standalone instance or to overwrite a unit/plist it did not write, registers, starts and succeeds only once the new instance answers HTTP and is the process the manager runs. Installing again with the same settings changes nothing; with different settings it is an update that keeps omitted choices (login, access). A failed update restores the previous definition, settings and running state; if even that fails, `status` says so and `install` or `uninstall` repairs it.
- **Restricted by default.** A first native installation runs with `--no-full-access` unless `--full-access` is given: unattended full access needs explicit consent. The worker refuses to start when the saved settings would widen the access recorded at installation.
- **Credentials only from `managed-secrets.json`.** The managed service never reads the environment or flags for secrets. Put them in `managed-secrets.json` in the state directory, owned by you with mode `0600` (symlinks, other owners and readable files are refused): `{"schemaVersion": 1, "authToken": "…", "databaseUrl": "postgres://…", "signalUrl": "…", "signalAccount": "…", "signalAttachmentsDir": "/abs/path"}` (all but `schemaVersion` optional; the database defaults to `postgres://localhost:5432/runfoundry`). RunFoundry never writes this file. `install` refuses when the previous service required a token or used another database than the file gives, and when Signal variables are set in your shell but not in the file. Unit files and plists hold only absolute paths (binary, home directory, state directory) and `PATH`.
- **Lifecycle commands follow the manager.** Once installed, `start`, `stop` and `restart` act through systemd/launchd; they refuse runtime flags (use `service install` to change settings) and `start --foreground`. `stop` keeps the service stopped until the next `start` (or the next login, when enabled). `status`, `logs` and `open` work as before; the worker never prints sign-in links, its output goes to the redacted log and `logs/crash.log`, not the journal.
- **Bounded recovery.** The worker records consecutive failures in `recovery.json`; after 5 (crashes, start errors, invalid configuration, or another instance holding the lock) it stops recovering and exits successfully, so neither manager restarts it. One minute of healthy running resets the count; `runfoundry start` or `service install` resumes recovery. `service status` shows the reason.
- **Files** in the state directory: `native-service.json` (manager, label, definition path, login, live, full access, paths; no secrets), `recovery.json`, `native-operation.json` while a change is in progress.

### Operating runs

Operating runs from the terminal (needs `curl` and `jq`; `RF_URL` changes the server):

```sh
scripts/rf list                                              # recent runs
scripts/rf start architecture-debate --brief-file spec.md    # start a run from a local prompt file
scripts/rf status <run|prefix|last>                          # every step: state, provider, duration, attempts, error; the run folder
scripts/rf logs <run> <step>                                 # the step's latest attempt logs (output: its answer)
scripts/rf watch <run>                                       # print changes until the run stops
scripts/rf continue <run> [step]                             # resume a stopped step's session
scripts/rf retry <run> [step]                                # Retry step, or every unfinished step
scripts/probe-provider.sh antigravity                        # tiny prompt through one CLI; shows the CLI's own error
```

Claude Code skills for this repository are in `.claude/skills/`: `runfoundry-runs` (debug, retry and finish runs without losing work), `runfoundry-workflow` (write workflow YAML) and `runfoundry-dev` (change the code: where things live, checks, repo rules).

## Concepts

| Term | Meaning |
|---|---|
| **Provider** | A way to get text from an AI, such as the `codex`, `claude` or `agy` CLI, or the demo stub. Interface: `Generate(ctx, prompt) → text`. |
| **Agent** *(planned)* | A named role in a workflow, for example "script writer". It combines a provider, an instruction template and a timeout. |
| **Workflow** | A reusable YAML template: its steps, which provider or action each uses, and how they depend on each other. Today the form asks only for a brief; `inputs` and saved **versions** are planned. |
| **Mode** | `sequential`: steps run in a fixed order, except that steps with `needs` run as soon as the steps they need succeed, so independent agents run in parallel (today; see [Parallel agents](#parallel-agents)). `orchestrated` *(planned)*: an orchestrator agent decides which agent runs next. |
| **Run** | One execution of one workflow with the user's form input. It stores a snapshot of the workflow, so later edits to the workflow do not change past runs. States: `queued` *(planned)*, `running`, `waiting_approval` *(planned)*, `succeeded`, `failed`, `canceled`, `interrupted`. |
| **Attempt** | One try of one step in a run, with its output or error. Every retry, automatic or manual, adds a new attempt. |
| **Chat** | A free-form conversation with one provider, outside any workflow. Each reply gets the conversation so far as a transcript; the oldest turns are dropped past 1 MiB. Chats reply independently of runs and of each other, one reply at a time per chat. In live mode a chat gets a short AI-written title after its first reply. |
| **Plan** *(planned)* | The orchestrator's list of steps for a run (`entity.Pipeline` in the code). The plan can change while the run is in progress. |

## How a run works

```mermaid
sequenceDiagram
    actor U as User
    participant UI as Vue app
    participant API as Go HTTP API
    participant RS as RunService
    participant O as Orchestrator (planned)
    participant P as Provider CLI
    participant DB as Postgres

    U->>UI: Open the catalog, pick a workflow
    UI->>API: GET /api/workflows/{id}
    API-->>UI: JSON: workflow with its inputs
    UI->>UI: Render the form from the inputs
    U->>UI: Fill in the form, Start run
    UI->>API: POST /api/runs {workflow, inputs: {brief}, workspace?, …}
    API->>RS: Start(workflow, inputs)
    RS->>DB: Save run (state=running, workflow snapshot)
    API-->>UI: 201 {id}
    UI->>UI: Router → /runs/{id}
    UI->>API: GET /api/runs/{id}/events (EventSource, SSE)
    API->>RS: Subscribe(run id)
    API-->>UI: event: snapshot (the run as GET /api/runs/{id} returns it)
    loop until finished, failed or canceled
        alt mode = sequential
            RS->>RS: next step from the YAML order (none left → finished)
        else mode = orchestrated
            Note over RS,O: Orchestrator runs here: once at start,<br/>then after every successful step
            RS->>O: Next(goal, inputs, outputs so far)
            O-->>RS: call_agent X with input Y, or finish
            RS->>DB: Save plan decision
            RS-->>UI: event: snapshot with the decision (planned)
        end
        RS->>DB: Save attempt (running)
        RS-->>UI: event: snapshot
        Note over O: Idle while the agent runs
        RS->>P: Generate(prompt), streamed
        P-->>RS: text as it is generated
        RS-->>UI: event: text {attempt, text}
        P-->>RS: output or error
        RS->>DB: Save attempt (succeeded / failed)
        RS-->>UI: event: snapshot
    end
    RS-->>UI: event: snapshot (succeeded / failed / canceled)
    Note over RS,O: On Retry the loop restarts with the unfinished steps<br/>(with the orchestrator: asked again with the failure as context).
```

Events are saved to Postgres **before** they are pushed, so the stream never shows something the database does not have. The live-update rules are in [Live updates (SSE)](#live-updates-sse).

## Running several runs at once *(planned)*

Today `RunService` runs one workflow at a time and rejects a second start with "busy". The plan allows several runs in parallel, with limits so the provider CLIs are not overloaded.

```mermaid
stateDiagram-v2
    [*] --> queued: Start, no free slot
    [*] --> running: Start, slot free
    queued --> running: a slot frees up
    queued --> canceled: Cancel
    running --> waiting_approval: agent needs approval
    waiting_approval --> running: Approve
    running --> succeeded
    running --> failed
    running --> canceled: Cancel
    running --> interrupted: app stopped
    failed --> queued: Retry
    interrupted --> queued: Retry
    succeeded --> [*]
    canceled --> [*]
```

| Limit | Flag | Default | Why |
|---|---|---|---|
| Runs executing at once | `-max-runs` | `3` | Bounds CPU, memory and the number of CLI processes |
| Calls in flight per provider | `-provider-limit` | `2` | Each CLI account has its own rate limits |

Rules:

- **Queue, don't reject.** A start with no free slot saves the run as `queued` and returns at once. Queued runs start oldest first when a slot frees. The run page shows the queue position.
- **One goroutine per run.** `RunService` keeps a map of active runs, each with its own cancel function. Cancel affects only that run. A queued run can be canceled before it starts.
- **Provider slots.** `Runner` takes a slot per provider before calling `Generate`, and waits (respecting cancel and the step timeout) if all slots are busy.
- **Restart.** On startup, `running` and `waiting_approval` runs become `interrupted`, as today, because a provider call may have been cut off. `queued` runs never called a provider, so they start again automatically.
- **Shutdown.** `Close` cancels every active run and waits for all of them to save their final state.
- **Separate work folders.** Each agent call runs in its own temporary working directory, so runs in parallel cannot see each other's files.

## System architecture

```mermaid
flowchart LR
    subgraph Browser["Browser: Vue 3 single-page app"]
        CAT["Workflow catalog"]
        FORM["Generated run form"]
        EDIT["Workflow editor + AI drafting chat"]
        RUNV["Run page: progress, retry, export"]
        CHAT["Chats"]
    end

    subgraph App["Go binary (one process, one port)"]
        STATIC["Static files<br/>web/dist via go:embed"]
        HTTP["JSON API<br/>/api/*"]
        SSE["SSE endpoint<br/>/api/runs/{id}/events"]
        subgraph Domain
            RS["RunService<br/>run lifecycle, retries, cancel,<br/>estimates, titles"]
            WS["WorkflowService<br/>create, edit, delete, validation"]
            CS["ChatService"]
            ORC["Orchestrator (planned)<br/>plan → act → observe"]
            RUN["Runner<br/>provider lookup"]
            BUS["Feed<br/>in-process publish / subscribe"]
        end
        REPO["Repositories"]
        AIP["AI provider adapters"]
        GHJ["GitHub (gh) and Jira (REST) adapters"]
        YAML["YAML repository<br/>bundled + your edits"]
    end

    PG[("Postgres<br/>runs, attempts, chats")]
    FILES[("YAML files<br/>workflows/, workflow-edits/")]
    CLI["codex / claude / agy CLIs"]
    CLOUD(("Provider clouds"))

    STATIC -. "index.html, JS, CSS" .-> Browser
    CAT & FORM & EDIT & CHAT --> HTTP
    RUNV -- "actions" --> HTTP
    SSE -. "live events" .-> RUNV & CHAT
    HTTP --> RS & WS & CS
    RS & CS -- "after each save" --> BUS
    BUS --> SSE
    RS --> ORC
    RS & CS --> RUN
    ORC --> RUN
    RS --> GHJ
    RUN --> AIP --> CLI --> CLOUD
    RS & CS --> REPO --> PG
    WS --> YAML --> FILES
```

The browser loads the Vue app and calls the API from the same address and port, so there is no CORS setup. The code follows a ports-and-adapters (hexagonal) layout. The domain (`internal/domain`) depends only on the standard library. It talks to Postgres, the CLIs and HTTP only through interfaces in `internal/domain/ports`.

## Web UI (Vue)

The UI is a Vue 3 single-page app in `web/`, built with Vite and TypeScript. It replaced the Go HTML templates. The build output, `web/dist`, is embedded into the Go binary with `go:embed`, so the app still ships as **one binary on one port**.

| Screen | Route | Purpose |
|---|---|---|
| Chat & Prompt Run (home) | `/` | Default screen. Type a prompt or **attach a file (`.md`, `.txt`, code, YAML)** via button or drag-and-drop. Use the **Workflow** dropdown: *No workflow* starts a chat with the chosen provider; selecting a workflow starts a run with the prompt/file as its brief, alongside any workspace, GitHub, and Jira pickers |
| Dashboard | `/dashboard` | Platform overview: workflow count, run totals, success rate, live provider health, and recent runs |
| Sidebar | every screen | Primary navigation plus chats and runs, newest first, grouped by day, with AI-written titles; settings (default chat and workflow provider) and light/dark theme |
| Workflows | `/workflows` | Workflow catalog with run history. **Add workflow**, edit, drag-and-drop step ordering, and AI drafting chat (see [The workflow editor](#the-workflow-editor)) |
| New run | `/workflows/:id/run` | Run form: brief textarea **with Attach file / drag-and-drop support** (send attached file directly or insert into the brief editor), workspace folder, GitHub repo/PRs, and Jira project/issues |
| Runs | `/runs` | Filterable list of all workflow runs with state badges and quick navigation |
| Run | `/runs/:id` | Live step pipeline (parallel groups, nested workflows), attempts and logs, streaming output over SSE, time estimates; Pause / Resume / Cancel / Retry / Retry step / Continue / Revise a step by chat / Download Markdown |
| Chat | `/chats/:id` | Conversation with file attachment support; Enter sends, Stop cancels the reply in progress. Replies stream in over SSE |
| Library | `/library` | Create and edit reusable **Skills** (Markdown instructions) and **Scripts** attached to agent steps |
| Agents, Providers, Integrations, Artifacts | `/agents`, `/providers`, `/integrations`, `/artifacts` | Inspect agent step definitions, CLI provider health/versions, GitHub/Jira connection status, and downloadable run outputs |
| Agent Setup | `/setup` | Install guides for Claude Code, Codex and Antigravity on macOS and Windows, with detection of the host OS and which CLIs are installed |

How it is served and built:

- **Serving.** Go serves `/api/*` itself. Any other path returns a file from `web/dist`, or `index.html` so Vue Router can handle the route.
- **Building.** `make build` runs `npm ci && npm run build` in `web/`, then `go build`. `web/dist` is not committed, only `web/dist/.gitkeep`, so a plain `go build` still works; the server then answers UI paths with "UI not built, run `make web-build`".
- **Development.** `make web-dev` starts Vite on port 5173 with hot reload. Vite forwards `/api` (including the SSE stream) to the Go server on port 7340, with `changeOrigin` on so Go's host check passes.
- **Libraries.** Kept small on purpose:
  - Vue Router for screens. No state library: each screen loads its data from the API and follows SSE; small shared stores (`web/src/stores`) keep the sidebar lists and settings.
  - [Pico CSS](https://picocss.com) (about 10 KB) styles plain HTML forms, tables and buttons, plus a little scoped CSS per component. No component library.
  - The editor is a form, not a code editor, with a read-only **View YAML** preview; no CodeMirror.
- **Security.** The Content-Security-Policy is `default-src 'self'; img-src 'self' data: blob: https: http:; media-src 'self' data: blob: https: http:; connect-src 'self'; frame-ancestors 'none'; base-uri 'none'`: no inline scripts, and scripts, styles and API calls only from the app itself. Images and media may come from other hosts so rendered AI answers can show them; `data:` is also needed for Pico CSS's inline SVG icons. Go's cross-origin protection and host check stay on all `/api` routes. Requests that change state are `POST` with a JSON body.

## HTTP API

JSON over HTTP, used only by the Vue app on the same origin. Errors return `{"error": "message"}` with a 4xx or 5xx status; the model, preference and supervision endpoints add a stable `code` (`{"error", "code"}`, see [docs/api.md](docs/api.md#error-codes)). The full contract of those endpoints is in [docs/openapi.yaml](docs/openapi.yaml). Rows marked *(planned)* are not built yet.

| Method | Path | Purpose |
|---|---|---|
| `GET` | `/api/info` | App mode, full access, chat providers and sign-in: `{live, fullAccess, providers, signedIn}` |
| `GET` | `/auth/local?code=` | Exchange a `runfoundry open` sign-in code for the session cookie, then redirect to `/`; `401` when the code is invalid or older than 10 minutes. Only without `-auth-token`, and not in multi-user mode |
| `GET` | `/api/auth/mode` | `{mode, minPasswordLength?, maxTokenLifetimeDays?}`: `local`, `shared_token` or `multi_user`; public |
| `GET` | `/api/auth/me` | The caller: `{principal: {id, kind, displayName, role, permissions, authMode, sessionExpiresAt}, csrfToken}`; `401 UNAUTHORIZED` / `SESSION_EXPIRED` |
| `POST` | `/api/auth/login` · `/api/auth/logout` | Multi-user sign-in `{username, password}` → `200 {principal, csrfToken}` and the session cookie; `401 INVALID_CREDENTIALS`, `429 AUTH_RATE_LIMITED`. Logout → `204` |
| `POST` | `/api/auth/setup` · `/api/auth/reset` | Set a password with a one-time secret `{secret, password}` → `204` |
| `PUT` | `/api/auth/password` | `{currentPassword, newPassword}` → `204`; the caller's other sessions end |
| `GET` / `DELETE` | `/api/auth/sessions[/{id}]` | The caller's sessions; revoke one |
| `GET` / `POST` / `DELETE` | `/api/auth/tokens[/{id}]` | Personal access tokens: list, create `{name, scopes, expiresAt? \| expiresInDays?}` → `201 {token, secret}` (shown once), revoke |
| `GET` / `POST` | `/api/users` | Admin: search (`q, role, status, limit, cursor`); provision `{username, displayName, email?, role}` → `201 {user, setup: {secret, expiresAt}}` |
| `GET` / `PATCH` | `/api/users/{id}` | Admin: read; change `{displayName?, email?, role?, status?, expectedRevision, reason?}`; `409 STALE_REVISION` / `LAST_ADMIN_REQUIRED` |
| `POST` | `/api/users/{id}/password-reset` · `/revoke-sessions` | Admin: issue a reset secret (`201`); revoke all sessions (`204`) |
| `GET` | `/api/roles` · `/api/security/audit` | Role definitions; the security audit (admin; filters `actorId, action, resourceType, resourceId, outcome, from, to`, cursor pagination) |
| `GET` | `/api/models` | Models you can choose for new runs: `{models: [{id, name, provider, available, isDefault, capabilities, unavailableReason?}]}`. The built-in catalog is Claude Opus, Sonnet and Haiku plus each other CLI's default model; `~/.config/runfoundry/models.json` (`{"models": [{id, name, provider, providerModel, isDefault?, capabilities?}]}`) replaces it. Provider availability is checked at most every 5 minutes |
| `GET` | `/api/preferences/model` | Your saved model: `{modelId, updatedAt}` (both `null` when none) |
| `PUT` | `/api/preferences/model` | Save `{modelId}` → `200 {modelId, updatedAt}`; `422` `INVALID_MODEL` or `MODEL_UNAVAILABLE`. It applies to runs started afterwards. `{modelId: null}` clears it, like `DELETE`. Needs a signed-in browser (`401` otherwise) |
| `DELETE` | `/api/preferences/model` | "Use workflow defaults": clear the saved model → `200 {modelId: null, updatedAt: null}`; new runs use each step's own or its provider's default model |
| `GET` | `/api/workflows` | Catalog: id, version, retries, steps, and `runSteps` (with Run workflow steps expanded); name, description and mode later |
| `GET` | `/api/workflows/{id}` | One workflow, same shape; `inputs` for the form later |
| `POST` | `/api/workflows` | Create a workflow from `{yaml}` → `201` with the workflow; validated like a run start |
| `GET` | `/api/workflows/{id}/definition` | The editor's view: `{id, yaml, retries, steps}` with prompts |
| `PUT` | `/api/workflows/{id}/definition` | Save `{yaml}`; the ID cannot change. Bundled workflows are saved as your own copy |
| `DELETE` | `/api/workflows/{id}` | Delete a workflow you created → `204`; bundled IDs (even edited) and workflows another one runs are refused |
| `POST` | `/api/workflows/draft` | AI drafting: `{description, provider, currentYaml?, chatId?}` → a draft `{id, yaml, retries, steps, chatId}`; nothing is saved |
| `GET` | `/api/workflows/{id}/estimates` | Usual step durations from earlier runs: `{steps: {<step>: {ms, samples}}}` |
| `GET` | `/api/skills`, `/api/scripts` | The library's skills or scripts: `[{name, description, content}]` |
| `PUT` | `/api/skills/{name}`, `/api/scripts/{name}` | Create or replace one → the saved item; `400` with the reason when invalid |
| `DELETE` | `/api/skills/{name}`, `/api/scripts/{name}` | Delete one → `204` |
| `POST` | `/api/workflows/validate` | Check a spec without saving it *(planned)* |
| `GET` | `/api/runs` | Run history, newest first: id, title, workflow, state, created |
| `POST` | `/api/runs` | Start a run: `{workflow, inputs: {brief}, workspace?, githubRepo?, pullRequests?, jiraProject?, jiraIssues?, signalGroups?, signalAllowWrites?, githubAccount?, profiles?, supervise?}` → `201 {id}`; `workspace` is an optional absolute folder path; `githubRepo` is `owner/repo` and `pullRequests` maps `read_pull_request` step IDs to pull request numbers; `jiraProject` is a project key and `jiraIssues` maps Jira step IDs to issue keys; `signalGroups` maps Signal step IDs to base64 group IDs and `signalAllowWrites` (default `false`) confirms live Signal sends; `githubAccount` is a gh login and `profiles` maps providers to profile names; `supervise: false` turns the [supervisor](#step-status-and-the-supervisor) off (it is on by default); `modelId` picks a model from `/api/models` for the run's steps of that provider (otherwise your saved preference, if any); `chatId` with `supervise: true` (and optionally `supervisionConfigRevision`) runs the chat's [supervision policy](#supervise-mode) instead of the AI supervisor and adds `execution` to the response; `supervision` (an inline policy, with `supervise: true` and without `chatId`) does the same for a run without a chat, after checking the policy against the workflow's steps. A step's own `model` always wins. The response adds `status`, `selectedModelId`, `effectiveModels` (step ID → model) and `supervision` when those features are served; `422` `MODEL_INCOMPATIBLE` when `modelId` fits no step; `version` added with versioned workflows |
| `GET` | `/api/folders?path=` | Subfolders of a local folder (home by default) for the workspace picker: names and paths only, hidden folders left out |
| `GET` | `/api/github/account` | The account `gh` is signed in as; `503` when `gh` is missing or signed out |
| `GET` | `/api/github/accounts` | Every account `gh` is signed in to for github.com: `[{login, active}]` |
| `GET` | `/api/github/owners?account=` | The signed-in user (or `account`) and their organizations |
| `GET` | `/api/github/repos?owner=&q=&page=&account=` | Repositories of an owner, most recently updated first, filtered by `q`, 30 per page |
| `GET` | `/api/github/pulls?repo=` | Open pull requests of `owner/repo`, for the number suggestions |
| `GET` | `/api/jira/account` | The Jira user the credentials belong to, and the site; `503` when Jira is not connected |
| `GET` | `/api/jira/projects` | Projects that user can see, sorted by key |
| `GET` | `/api/integrations/signal/status` | `{configured, reachable, account, liveWritesEnabled}`; always `200`. `account` is masked (`+••••4567`) |
| `GET` | `/api/integrations/signal/groups` | `[{id, name}]`: groups the account is a member of and has not blocked, sorted by name; `503` when Signal is not set up or the daemon is down, `504` on timeout |
| `POST` | `/api/integrations/signal/test` | `{groupId, allowWrites?}` → `{timestamp, target, dryRun}`. Sends a fixed test message to an eligible group only with `-live` and `allowWrites: true`; otherwise a preview (`timestamp: 0`, `dryRun: true`) |
| `GET` | `/api/runs/{id}` | Full run: title, state, brief, steps (with resolved `needs`), attempts, `blocked` and `continuable` step IDs, `selectedModelId`, `effectiveModels` and `supervision`; decisions later |
| `POST` | `/api/runs/{id}/supervise` | Turn the supervisor on for an existing run (a body `{chatId, supervisionConfigRevision?}` or `{config}` starts a [supervised execution](#supervise-mode) with that policy instead) → `202` with the new session, `200` with the same session when repeated; `409` `RUN_NOT_ELIGIBLE` for a completed or canceled run, `503` `PROVIDER_UNAVAILABLE` without the supervisor's provider. A running run adopts it at once (it also decides about steps that already failed); a failed or interrupted run runs again, with the supervisor deciding first about its stopped steps; a paused run keeps it for when it resumes |
| `GET` | `/api/runs/{id}/supervision` | `{runId, sessionId, status, eligible, reason, revision, updatedAt}`; `status` is `inactive`, `starting`, `active`, `waiting_for_user`, `completed` or `failed` |
| `POST` | `/api/runs/{id}/supervision/retry` | Retry a failed activation: `{expectedRevision}` → `202`; `409` `STALE_REVISION` or `RUN_NOT_ELIGIBLE` |
| `GET` | `/api/metrics` | Prometheus metrics of [supervise mode](#supervise-mode) |
| `POST` | `/api/supervision/validate` | Validate a [supervise-mode](#supervise-mode) policy draft without storing it: `{workflowId?, config}` → `200 {valid, errors, warnings}`; partial drafts get the defaults |
| `GET` | `/api/runs/{id}/supervision/execution` | The run's supervised execution: `{runId, status, revision, currentStepId, retryCount, loopIteration, nextAttemptAt, allowedCommands, intervention, updatedAt}`; `404 SUPERVISION_NOT_FOUND` for a run without one |
| `GET` | `/api/runs/{id}/supervision/decisions` | Decision history, newest first: `?limit=` (1–200, default 50) and `?cursor=` → `{items, nextCursor}` |
| `POST` | `/api/runs/{id}/supervision/commands` | `{command: stop\|continue\|retry\|resume\|resolve, expectedRevision, requestId, stepId?, reason?, interventionId?, resolution?}` → `202 {accepted, requestId, execution}`; `409` `STALE_REVISION`, `INVALID_TRANSITION` or `IDEMPOTENCY_CONFLICT`, `403 ACTION_FORBIDDEN` |
| `GET` | `/api/runs/{id}/events` | SSE stream of run changes (see [Live updates](#live-updates-sse)); snapshots include `supervision`, and a `supervision.updated` event follows each snapshot whose supervision changed. Supervised executions add `supervision.execution.updated`, `supervision.retry.scheduled`, `supervision.intervention.required`/`resolved` and `supervision.decision.created`/`updated`, each in an `{eventId, runId, revision, occurredAt, data}` envelope |
| `POST` | `/api/runs/{id}/cancel` | Cancel the active run → `204` |
| `POST` | `/api/runs/{id}/pause` | Pause the active run: stop its steps, keep it resumable → `204` |
| `POST` | `/api/runs/{id}/resume` | Resume a paused run → `204` |
| `POST` | `/api/runs/{id}/retry` | Retry a failed or interrupted run → `204`. Steps that succeeded keep their output; every unfinished step runs again. `?step=<id>` retries only that step and the steps that need it; add `&resendSignal=true` to confirm resending a Signal step that sent, or may have sent, its message (otherwise `409`). `resendSignal` other than `true`/`false`, or without `step`, is a `400` |
| `POST` | `/api/runs/{id}/fixes/promote` | Save the [fix steps](#step-status-and-the-supervisor) the supervisor added to a stopped run into the workflow it came from, each before the step it repaired → `200 {workflow, promoted, skipped: [{step, reason}]}`; fix steps already saved count as promoted, and a fix for a step of a Run workflow step is skipped. `409` while the run is running. The run's `fixes` (`[{step, for, reason, promoted}]`) lists them |
| `POST` | `/api/runs/{id}/continue` | Finish stopped steps → `204`: an agent step resumes its CLI session; a step without one continues from its partial output. `?step=<id>` continues one step; other unfinished steps start over |
| `POST` | `/api/runs/{id}/revise` | Body `{"step": "<id>", "message": "<change>"}` → `204`: a succeeded agent step changes its output as the message asks (in its CLI session when it kept one, otherwise with its prompt, previous output and the message), then every step that needs it runs again. Allowed when the run succeeded, failed, was interrupted or is paused; `409` while it runs |
| `POST` | `/api/runs/{id}/approve` | Continue a run waiting for approval (phase 5, *planned*) |
| `GET` | `/api/runs/{id}/export` | Download the result as Markdown |
| `GET` | `/api/chats` | Chats, most recently active first |
| `POST` | `/api/chats` | Start a chat: `{provider, content, supervision?}` → `201 {id}`; with a [supervision](#supervise-mode) policy → `201 {id, provider, runId, supervision: {enabled, configId, revision}}` (`422 INVALID_POLICY` / `UNSAFE_EXPRESSION` with `details`, and no chat is created) |
| `GET` / `PUT` | `/api/chats/{id}/supervision` | The chat's newest supervision policy; `PUT {expectedRevision, config}` stores the next revision for runs started afterwards (`409 STALE_REVISION`) |
| `GET` | `/api/chats/{id}` | Chat with its title, messages and `pending` |
| `GET` | `/api/chats/{id}/events` | SSE stream of chat changes and reply text |
| `POST` | `/api/chats/{id}/messages` | Send `{content}` → `202`; the reply is generated in the background, `409` while one is pending |
| `POST` | `/api/chats/{id}/cancel` | Stop the reply in progress → `204` |
| `PUT` | `/api/chats/{id}/run` | Link the chat to a run: `{runId}` (`null` unlinks) → `200` with the chat, whose `runId` the chat page uses to show the run and its **Supervise Run** button; `404 RUN_NOT_FOUND` / `CHAT_NOT_FOUND` |
| `DELETE` | `/api/chats/{id}/run` | Unlink the chat's run → `200` with the chat |
| `GET` | `/api/providers` | Installed providers and sign-in status *(planned)* |
| `GET` | `/api/profiles` | Provider profiles: `[{provider, name, configDir?, env?}]` |
| `PUT` / `DELETE` | `/api/profiles/{provider}/{name}` | Create or replace (`{configDir?, env?}`), or remove a profile; the config folder is created |
| `GET` | `/api/profiles/{provider}/{name}/status` | Whether the CLI is signed in under the profile, and the sign-in command: `{available, status?, error?, signIn?}` |

## Live updates (SSE)

The run and chat pages receive changes through Server-Sent Events: `GET /api/runs/{id}/events` and `GET /api/chats/{id}/events`. Each page opens one `EventSource`.

| Event | Sent when | Data |
|---|---|---|
| `snapshot` | The stream opens or reconnects, and after every saved change | The same JSON as `GET /api/runs/{id}` or `GET /api/chats/{id}` |
| `text` | An agent or chat reply generates text | `{text}`; for runs also `attempt`, the index of the running attempt, because parallel steps stream at once |

Rules:

- **Save first, then publish.** Services publish to an in-process feed after each successful save, and the SSE handler subscribes to one run or chat. Only one app instance uses a database schema (advisory lock), so the feed does not need to cross processes. With several instances it would move to Postgres `LISTEN/NOTIFY`.
- **Reconnects.** `EventSource` reconnects on its own and gets a fresh `snapshot`, so missed events never matter. If the stream fails, the page falls back to polling the GET endpoint every second while the run or reply is active.
- **Long-lived connections.** Each write has its own 30-second deadline instead of the server's, and a `: ping` comment every 15 seconds keeps idle streams open and notices dead clients. Streams end when the client leaves or the server shuts down.
- **Actions stay plain HTTP.** Start, Cancel, Retry and Continue are normal `POST` requests. SSE only carries data from the server to the browser.
- **Security.** The stream uses the same host check as the rest of `/api`, and the CSP allows it through `connect-src 'self'`.
- **Identity (multi-user mode).** A stream authenticates with the session cookie (never a credential in the URL) and checks it again every 3 seconds without extending the session: `identity.permissions.updated` (refetch the controls; the execution revision may be unchanged), and `identity.session.revoked` or `identity.account.disabled`, after which the stream ends. Supervision events list only the commands the stream's caller may send.
- *(Planned)* With the orchestrator, its decisions arrive in the same snapshots.

## The orchestrator agent *(planned)*

In `orchestrated` mode, a workflow does not fix the order of its steps. It declares a **goal** and a set of **agents**. The orchestrator is an LLM call that picks the next action after each step.

```mermaid
flowchart TD
    START(["Run starts"]) --> CTX["Build context:<br/>goal, form inputs, agent catalog,<br/>outputs so far, budget left"]
    CTX --> ASK["Ask orchestrator provider<br/>for the next action (JSON)"]
    ASK --> VAL{"Valid action?<br/>known agent, within budget,<br/>prompt size OK"}
    VAL -- "no (max 2 repairs)" --> ASK
    VAL -- "invalid again" --> FAIL(["Run failed:<br/>orchestrator error"])
    VAL -- "call_agent" --> GATE{"Agent needs<br/>approval?"}
    GATE -- yes --> WAIT["Pause: waiting_approval<br/>user approves or edits"] --> EXEC
    GATE -- no --> EXEC["Run agent via provider<br/>save attempt"]
    EXEC --> CTX
    VAL -- "finish" --> DONE(["Run succeeded<br/>final output = chosen step output"])
```

Each decision is JSON validated against a fixed schema:

```json
{ "action": "call_agent", "agent": "script", "input": "Write the script from the outline…", "reason": "Outline is ready" }
{ "action": "finish", "result_from": "scenes", "reason": "All scenes have prompts" }
```

Guardrails:

- **Closed set of agents.** The orchestrator can call only agents declared in the workflow. Step outputs are passed as data and are never run as shell commands.
- **Budgets.** `max_steps` and a timeout for the whole run stop loops. Each agent keeps its own timeout.
- **Recorded decisions.** Every decision and its reason is saved as part of the plan, so a run can be audited and resumed after a restart.
- **Human checkpoints.** An agent marked `approval: true` pauses the run until the user continues.
- **Same retry model.** A failed agent call fails the run as it does today. **Retry** asks the orchestrator again with the failure as context.

Sequential mode stays the default. It is cheaper and predictable, and an orchestrated workflow can be tested against a sequential version of itself.

**Which model runs the orchestrator.** By default it uses the signed-in `claude` CLI, so no API key is needed. A workflow can choose another provider with `orchestrator.provider`. The orchestrator talks to providers through the same `Provider` interface as agents, so a direct Claude API provider can be added later without changing the orchestrator. The validate-and-repair loop above handles the CLI's less strict JSON output.

**No Temporal.** The run state, attempts and decisions already live in Postgres, and a run can resume from them after a restart. Temporal would add a separate server and worker processes to install and run, for one local user. It is worth revisiting only if runs need to be spread across several machines.

## Configuring a workflow

Workflows are YAML files, which keeps them easy to review in git.

- **Bundled** workflows are the `*.yaml` files in `workflows/`, embedded in the binary (or read from disk with `-workflows <dir>` / `make run-dev`). They are read-only.
- **Yours**: creating or editing a workflow in the UI writes a YAML file to `$UserConfigDir/ai-workflow-runner/workflow-edits/` (macOS: `~/Library/Application Support/ai-workflow-runner/workflow-edits/`), or to `<dir>/.edits/` with `-workflows <dir>`. A file there overrides a bundled workflow with the same ID, so editing a bundled workflow saves your own copy. Only workflows you created can be deleted; a bundled ID, edited or not, cannot.
- Every save is validated like a run start: unknown providers, bad `needs`, references to steps that are not needed, invalid timeouts, retries, models or efforts are refused with the reason.
- Storing workflows in Postgres with versions is planned (roadmap phase 2).

### The workflow editor

**Workflows → Add workflow**, or **Edit** on a workflow, opens the editor:

- **Master-detail.** The step list is on the left; the selected step's form is on the right: provider (or GitHub / Jira action, or Run workflow), prompt, and *Advanced options*: model, effort, response structure, timeout, retries. The workflow's default **Retries** sits next to its ID.
- **Layout.** Drag a step to reorder it, or onto another step to run them in parallel. *Add parallel agent* and *Add step after group* build the same `needs` from buttons.
- **AI chat.** Describe the workflow (or a change) and pick a provider; the AI drafts the YAML from the current form (`POST /api/workflows/draft`) and you review it before saving. It knows the saved workflows and uses `uses:` to reuse one.
- **View YAML** shows exactly what will be saved.

### Today: sequential steps

```yaml
version: 1
id: boxing-lesson
steps:
  - id: outline
    provider: codex
    prompt: |
      Create a beginner boxing fitness lesson outline from this brief.
      {{ input.brief }}
  - id: script
    provider: claude
    prompt: |
      Turn this outline into a scene-by-scene video script.
      {{ steps.outline.output }}
```

### Parallel agents

A step can list the steps it waits for in `needs`. Steps whose needs have all succeeded run at the same time, up to `-max-parallel` (default 4) per run. A workflow with parallel steps still has one Run button, one run ID and one history entry.

```yaml
version: 1
id: second-opinion
steps:
  - id: agent-a
    provider: claude
    needs: []                  # start immediately
    prompt: "Answer: {{ input.brief }}"
  - id: agent-b
    provider: codex
    needs: []                  # runs alongside agent-a
    prompt: "Answer: {{ input.brief }}"
  - id: combine                # optional: a workflow can end after the agents
    provider: claude
    needs: [agent-a, agent-b]  # waits for both
    prompt: |
      Merge these answers:
      {{ steps.agent-a.output }}
      {{ steps.agent-b.output }}
```

- **Omitting `needs`** means "after the step listed before me", so existing workflows stay sequential. `needs: []` starts the step when the run starts.
- **Checked before a run starts.** `needs` may only name steps listed earlier, which rules out cycles. `{{ steps.<id>.output }}` may only name a step the step needs, directly or through other steps.
- **Failures.** When an agent fails, agents that do not depend on it keep running. Steps that need it are shown as blocked and the run fails once nothing else can run. **Retry** reuses every successful output and runs only the unfinished steps. **Continue** can target one agent's partial output. **Cancel run** stops every running agent. **Pause** stops them too, but keeps the run resumable: the run shows as *paused*, every stopped step keeps its files and CLI session, and **Resume** picks each one up from its session, then runs the rest. A canceled run is final: it offers no Retry or Continue. Stopping the server leaves a run *interrupted*, which Continue and Retry pick up like a paused one.
- **Editor.** *Add parallel agent* adds a sibling with the same prerequisites. *Add step after group* adds a step that needs every agent in the group. The workflow assistant can also lay out parallel agents from a request like "have two agents answer independently, then combine their answers".

### Model, effort and retries

```yaml
version: 1
id: feature-loop
retries: 2                       # every step retries up to 2 times when it fails
steps:
  - id: plan
    provider: claude
    model: claude-opus-5-5       # optional: the CLI's default when omitted
    effort: high                 # optional: none, minimal, low, medium, high, xhigh, max
    prompt: "Plan: {{ input.brief }}"
  - id: frontend
    provider: antigravity
    model: gemini-4-neon-medium
    effort: low
    retries: 3                   # this step's own retries
    timeout: 15m
    prompt: "Build the UI for: {{ steps.plan.output }}"
  - id: open_pr
    provider: github
    action: create_pull_request
    retries: 0                   # never retried automatically
    title: "{{ input.brief }}"
    head: ai/feature
```

- **`model` / `effort`** apply to agent steps only. They are passed as `--model` / `--effort` to `claude` and `agy`, and as `--model` / `-c model_reasoning_effort=…` to `codex`. Each CLI decides which values it accepts (`agy models` lists Antigravity's). The step's log shows them: `Step "plan" started (provider=claude, model=claude-opus-5-5, effort=high, …)`. Without them the CLI's own default is used.
- **`retries`** (0–5) on the workflow applies to every step that has none; on a step it overrides the workflow, and `0` turns retrying off. A failed step runs again after 10 s, then 30 s, then 60 s for each further retry, starting over rather than continuing partial output. Each try is its own attempt on the run page, and the failed one logs `Retrying automatically in 10s (retry 1 of 2)`. The run fails only when the retries run out. Cancel stops a pending retry.
- **`optional: true`** marks a step whose failure does not block the workflow. Without [supervise mode](#supervise-mode) it changes nothing; under supervise mode a person (Continue) or a rule (`step.required` is false) may continue past its failure: the step gets a skip note as its output and the steps that need it run. Steps are required by default.
- In a workflow run by a **Run workflow** step, a step without retries uses the Run workflow step's `retries`, else its own workflow's, else the parent's.
- GitHub and Jira writes are safe to retry: they reuse the issue, pull request or comment an earlier try created.
- The **Retry** button on a failed run still works as before: it reruns the unfinished steps, with their automatic retries.
- **Continue** on a stopped agent step resumes the step's own CLI session, with everything it already read, wrote and ran, in the same folder, instead of starting over: `claude --resume <id>`, `codex exec resume <id>`, `agy --conversation <id>`. Each CLI keeps its sessions for this (Claude in `~/.claude/projects/`, Codex in `~/.codex/sessions/`, Antigravity in `~/.gemini/antigravity-cli/conversations/`), and each step logs its session ID. A step without a session (an older run) continues from its partial output as before.
- **Revise a step by chat.** Under a succeeded agent step, type what to change ("make it shorter", "add error handling") and press **Revise**. The step resumes its CLI session with your message (or, without a session, gets its prompt, its previous output and your message), and its reply replaces the step's output. Every step that needs it runs again on the new output. Each revision is a new attempt that shows your message above it, so the step's attempts read as a conversation. The run must not be running: wait for it to finish or pause it first. GitHub, Jira and Run workflow steps cannot be revised.
- **`check`: decide in code whether a step has work to do.** An agent step can name a shell command, for example `check: make test`. The engine runs it in the run's folder (timeout: the step's, at most 15 minutes) before calling the agent. Exit 0 → the step succeeds at once with `RETRY_STATUS: NOT_NEEDED` and the check's output, and no CLI is started. Non-zero → the end of its output is added to the prompt, the agent runs, and the check runs again afterwards; if it still fails, the step fails (so `retries`, Retry and Continue apply) even when the agent claimed success. Revise and resumed sessions skip the check before the agent. A run without a folder skips the check.
- **Steps that report a failure or a warning fail.** See [Step status and the supervisor](#step-status-and-the-supervisor).
- **Automatic retries of an agent step resume its session** rather than starting over, so a step that timed out after 55 minutes does not redo those 55 minutes.
- **Agent work is never deleted.** With full access, even a CLI call without any workspace (a chat, a title) works in a kept folder under `~/ai-workflow-runner/scratch/`.
- **Retry step** on a failed, canceled or interrupted step reruns only that step from scratch, then the steps that need it; other failed branches stay as they are, and steps that succeeded keep their output. On a step that succeeded, the button reads **Rerun from here** and reruns it together with every step after it that needs it, replacing their results. It shows when the step's own prerequisites have succeeded (`POST /api/runs/{id}/retry?step=<id>`). While parallel steps are still running, a failed step can already be retried: it starts over and joins them, instead of waiting for the run to stop.
- In the editor: **Retries** next to the workflow ID, and **Check command**, **On warning**, **Profile**, **GitHub account**, **Model**, **Effort** and **Retries** under a step's *Advanced options*.

### Accounts: GitHub accounts and provider profiles

- **GitHub.** `gh` can be signed in to several accounts (`gh auth login` once per account). The start form shows an **Accounts → GitHub** picker when there is more than one; the default is gh's active account. A step can set `github_account: <login>`. GitHub steps and the run folder's clone run as that account, and agent steps get its token as `GH_TOKEN` / `GITHUB_TOKEN`, so their `gh` calls and `git push` over HTTPS use it. gh's active account is never switched. Remotes that use SSH keep using your SSH keys.
- **AI providers.** Under **Providers → Profiles**, add a profile per extra account: a name and a config folder (`CLAUDE_CONFIG_DIR` for Claude, `CODEX_HOME` for Codex), and optionally more environment variables. Sign the profile in once with the command the page shows, for example `CLAUDE_CONFIG_DIR=~/.claude-work claude auth login` or `CODEX_HOME=~/.codex-work codex login`. A run can choose a profile per provider when it starts, and a step can set `profile: <name>`. Profiles are stored in `~/Library/Application Support/runfoundry/profiles.json`. Concurrency caps count each profile separately, and Continue/Revise resume a session under the profile it ran as. Antigravity has no documented config-folder setting, so its profiles can only set environment variables.

### Step status and the supervisor

**Every agent step reports its own status.** The engine adds a short contract to each agent prompt: end the reply with `STEP_STATUS: DONE | WARNING | FAILED - <why>`.

- `DONE` → the step succeeds.
- `FAILED` → the step fails, and `retries`, Retry and Continue apply.
- `WARNING` → the step finished but left something undone, for example a pull request that a ruleset kept from merging. By default the step **fails** with that line, and it is not retried automatically, because a rerun rarely fixes the cause. Set `on_warning: pass` on the workflow or on a step to let warnings pass; the warning then goes into the step's log.
- No `STEP_STATUS` line (an older prompt, or an agent that ignored the contract) → the engine reads the reply's other status lines. Any `…STATUS:` or `… STATUS:` line whose last value is `BLOCKED`, `FAILED`, `FAILURE`, `ERROR`, `INCOMPLETE` or `NOT_…` (for example `MERGE STATUS: NOT MERGED`) fails the step. `NOT_NEEDED`, `NOT_REQUIRED` and `NOT_APPLICABLE` count as fine. A later line with the same name overrides an earlier one, and template lines that list choices (`A | B`) are ignored.

**The supervisor** is an AI (Claude by default) that decides what to do when a step fails or an agent step warns. It is **on by default** for every run: the start form's **Supervise this run** box is ticked, and unticking it (`"supervise": false`) turns it off for that run, even when the workflow sets `supervisor:`. A workflow's `supervisor:` only chooses its settings. When the default provider (the `claude` CLI) is not available, the default supervisor is simply off and the run starts as usual. It runs only on a failed or warning step, after its automatic retries. Other branches of the run keep running while it decides. It supervises agent, GitHub and Jira steps; a failed Signal step only gets an explanation (`fail` or `ask_human`), because a message is never sent twice, and a Run workflow step is supervised through the steps it runs. It reads the run's brief, the step's task (or a GitHub or Jira step's settings), its log, its reply and the error. It runs in the run folder, so it can look at the repository before deciding (read-only when the app is not in full-access mode; it is told not to change anything either way). Then it picks one action:

| Action | Effect |
|---|---|
| `retry` | Runs the step again: an agent step with an extra instruction, like Revise; a GitHub or Jira step as it is |
| `continue` | Resumes an agent step's session, like Continue |
| `accept` | Marks an agent step succeeded with its output; the steps that need it run |
| `fix` | Adds a temporary **fix step** before the step and runs the step again after it (see below) |
| `fail` | Leaves the step failed |
| `ask_human` | Leaves the step failed and logs a question for you |

**Fix steps.** When a step fails because of something an agent can repair in the run folder or the repository (a missing branch or label, a wrong default branch, a missing setup step), the supervisor writes the repair as a task, and RunFoundry adds an agent step `fix-<step>` (run by the supervisor's provider, profile and model, with the step's GitHub account) to **the run's own copy** of the workflow, right before the failed step, which then needs it. Once no step is running, the run goes on from the fix step: then the failed step runs again (an agent step resumes its session), then what needs it. The workflow itself does not change. The run page lists the fix steps, and **Save to workflow** (`POST /api/runs/{id}/fixes/promote`, once the run has stopped; needs `supervision.policy.write`) adds them to the workflow, each before the step it repaired, so later runs do the repair up front. The task is written to check first and change only what is missing, so it is safe to run again. At most 2 fix steps are added before one step, and 10 to one run.

```yaml
supervisor:              # all fields optional; `supervisor: {}` uses Claude's defaults
  provider: claude
  profile: work
  model: claude-opus-5-5
  effort: high
  max_interventions: 2   # decisions per step, at most 5 (default 2)
```

Guardrails:

- It acts on at most `max_interventions` failures of each step. After that, the step stays failed.
- A fix step gets the same guardrails in its task, and a fix that would bypass protections is refused like an instruction.
- An instruction that would bypass protections (`--admin`, force pushes, `--no-verify`, skipping reviews or checks, disabling rules, `reset --hard`, deleting `main`/`master`/`develop`) is refused and turned into `ask_human`.
- An answer that is not valid JSON gets one repair request; a second invalid answer leaves the step failed.
- Every decision and its reason is written to the step's log as `Supervisor: <action> — <reason>`.

### Supervise mode

**Supervise mode** supervises a run with a deterministic, auditable policy instead of (or before) the AI supervisor. A chat can carry a policy (`POST /api/chats` with `supervision`, or `PUT /api/chats/{id}/supervision`); a run started from it with `{chatId, supervise: true}` snapshots the policy immutably, so editing the chat's policy later never changes a running run. A run started without a chat can carry an inline policy (`POST /api/runs` with `{supervise: true, supervision}`), validated before the run starts. An existing run can be supervised explicitly with `POST /api/runs/{id}/supervise {chatId}`; linking a chat alone never changes a run. Enabled policies need a signed-in principal. A chat and its policy are stored in one transaction (and a policy can only belong to an existing chat). A supervised run is created on hold and released only once its policy snapshot and checkpoint are stored, so no step ever runs unsupervised; if that fails the run is discarded before any step starts.

- **Policy.** `{schemaVersion: 1, enabled, instructions, decisionMode: rules|hybrid, rules, retryPolicy, limits, requestedCapabilities}`. Defaults: disabled, 3 retries after the first attempt (`network_timeout`, `rate_limited`, `server_error`), 5 s initial delay, exponential backoff with ±10% jitter capped at 300 s (a provider's `Retry-After` is honored), then pause; 100 loop iterations across all loops, 60 minutes of execution, 24 hours for a person to answer. Deployment maximums (10 retries, 1 hour delay, 1000 iterations, 24 hours, 7 days) always win. `POST /api/supervision/validate` checks a draft.
- **Rules** are `if` (with `elseIf` and `else`) and `while` blocks over a restricted, typed condition tree: `eq ne gt gte lt lte contains startsWith endsWith in exists`, grouped with `all any not`, on `step.*`, `steps.<id>.status|output`, `error.category|message`, `retry.count|max`, `loop.iteration`, `pr.*` and `ci.*`. No code, templates or scripts run; keys that ask for them are refused as `UNSAFE_EXPRESSION`. Loops need a wait, `maxIterations` and `timeoutSeconds`. A condition that reads a value the situation lacks pauses for a person instead of guessing. An `if` rule with `on: success` runs after each step succeeds, during normal execution (conditional control flow: for example stop when `steps.plan.output` contains `NOTHING TO DO`); it may only `stop`, `pause` or `continue`. Rules without `on` (or `on: failure`) decide about failures.
- **Decisions** follow a fixed precedence: safety restrictions (merge conflicts, missing approvals, missing permissions and branch protection always pause; nothing bypasses branch protection), then your rules in order, then the default recovery (retry transient errors, wait 30 s for pending checks, correct failed checks or rejected pull request text, pause on anything unknown), then, for `hybrid` policies, an AI diagnosis. A safety guard checks every decision: retries and corrections stop at the budget and apply the fallback (a `stop` fallback ends the execution as `stopped`, like the Stop command), and `continue` never skips a required step. Steps are required unless they set `optional: true` (`step.required` is then false): continuing past a failed optional step completes it with a skip note and runs the steps after it, automatically by a rule or by a person with Continue while paused. `already_merged` is never retried: when GitHub confirms the pull request is merged the step's outcome is reused, otherwise a person checks. Every decision, including the ones the guard blocked and every human command, is stored with its source, sanitized evidence and outcome.
- **AI-assisted diagnosis** (`decisionMode: hybrid`) reuses the AI supervisor's settings: its provider (the workflow's `supervisor:` settings, or Claude), model, profile, repair-once JSON answer and forbidden-instruction guard. It always runs on the sandboxed, read-only providers without a workspace (Claude with its tools off), never on full-access ones, because it reads untrusted failure evidence. It runs as a durable job, so stop stays available while it thinks and its answer is dropped if anything changed meanwhile. It may only propose `retry`, `wait`, `pause`, `stop`, or `fix_and_retry` when a correction capability is granted; failure evidence is passed as untrusted data. A failure goes to a person only when the diagnosis is inconclusive (an error, an invalid answer, low confidence) or concludes a person must act.
- **Corrections** (`fix_and_retry`) run through a constrained executor: it reruns one agent step with an instruction (the AI supervisor's retry mechanism), inside the provider's own sandbox. It needs a capability the policy requests (`requestedCapabilities`) and the deployment grants: `auto_fix` for agent steps (failed checks, or a diagnosed fix), `metadata_fix` for pull request or issue text GitHub rejected (the correction goes to the agent step whose output the GitHub step used). `RUNFOUNDRY_SUPERVISION_CAPABILITIES` lists what the deployment grants (default both, or `none`); live full-access providers get none whatever it says, because their agents have no sandbox. Conflict resolution is never automatic. The instruction must not bypass protections and always carries fixed constraints (no merging, no force-push, no `--no-verify`, no weakening checks). Corrections use the retry budget, and the decision stays `pending` until the corrected step succeeds (`succeeded`) or fails again (`failed`).
- **Pull request and CI state.** Rules can read `pr.number`, `pr.status`, `pr.mergeable`, `pr.merged`, `pr.reviewDecision`, `ci.status` and `ci.failedChecks` of the run's pull request (the one a `create_pull_request` step opened, else the one a `read_pull_request` step reads), through a read-only `gh pr view`. It is read outside the run's lock, never merges or changes anything, and when it is unavailable a rule that needs it pauses. Recoveries that depend on it read it whatever the rules say: waiting for pending checks rereads them (still pending waits again within the loop budget, passed runs the waiting step once, failed is decided as `ci_failed`, unreadable pauses) instead of running the step again, and `resume` or `retry` after an intervention about checks, a required approval, a conflict or a merge is refused until GitHub confirms the condition is gone (a retry to fix failed checks is allowed); the run page's controls go through the same check.
- **Execution** has its own status, separate from the activation status: `pending`, `running`, `retrying`, `waiting`, `paused` (a person must act; the intervention lists its resolutions and deadline), `stopped`, `completed` or `failed` (the policy gave up; a manual retry is still possible). Retries, rechecks and deadlines are durable jobs in PostgreSQL, claimed with `FOR UPDATE SKIP LOCKED` under leases, so a restart resumes from the stored checkpoint without repeating finished steps, and a waiting or paused run holds no engine capacity. A dispatch is stored as an intent before the engine is called and its job is finished only with the recorded outcome, so a restart in between either dispatches it (it never happened) or only records it (the run shows a new attempt): a retry is never lost or repeated. When the engine is busy with another run, a retry waits without using its budget.
- **Commands** (`stop`, `continue`, `retry`, `resume`, `resolve`) need the current `revision` and a unique `requestId`; repeating a request returns its first result. Stop is stored before it is acknowledged and cancels scheduled work. For a supervised run, the run page's Cancel, Pause, Resume, Retry, Continue and Revise go through the same checks.
- **GitHub writes** that are retried are recorded as operations. Before a retried `create_pull_request` or `create_issue` writes, it looks on GitHub for the pull request (same head and base) or issue an earlier attempt may have opened and reuses it; when that lookup fails it writes nothing and the step fails, so the supervisor pauses rather than risk a duplicate. Each reuse is counted.
- **Metrics.** `GET /api/metrics` serves Prometheus metrics (behind the auth token like all of `/api`): `supervision_decisions_total`, `supervision_decision_duration_seconds` (deterministic vs AI), `supervision_retries_total` (automatic, corrective, manual), `supervision_retry_exhausted_total`, `supervision_interventions_total`, `supervision_intervention_duration_seconds`, `supervision_recovery_total`, `supervision_duplicate_operations_prevented_total`, `supervision_safety_blocks_total`, `supervision_jobs_pending` and `supervision_event_delivery_duration_seconds`.
- Supervise mode is on unless `RUNFOUNDRY_SUPERVISE_MODE=off`; turning it off keeps the stored executions for later. The contract is in [docs/openapi.yaml](docs/openapi.yaml).

### Skills and scripts (Library)

The **Library** page (sidebar) holds your own **skills** and **scripts**, and any agent step can use them. In the editor, tick them under a step's *Advanced options*. In YAML:

```yaml
  - id: build
    provider: claude
    skills: [go-conventions, pr-checklist]   # instructions the agent follows
    scripts: [run-tests, lint]               # commands the agent may run
    prompt: "Implement: {{ input.brief }}"
```

- **Skills** are Markdown instructions with a one-line description, in Claude's skill format. **Claude** loads them as real skills: each step gets a plugin passed with `--plugin-dir`, and the prompt tells Claude to invoke `/runfoundry:<skill>`. In read-only mode Claude also gets its `Skill` tool. **Codex** and **Antigravity** get the skill text in their prompt.
- **Scripts** are written to a folder of their own, made executable (`sh` when there is no `#!` line), and listed in the prompt with their paths and descriptions. Claude and Antigravity also get the folder through `--add-dir`. Agents can only run commands with full access (`make run-live`).
- Nothing is written into the run folder, so agents never commit the tools. The tools folder is `~/ai-workflow-runner/tools/<run>/<step>/` in live mode, or under the system temp folder otherwise. It is rewritten on each attempt at the same path, so a resumed session still finds it. The step's log shows what it got, for example `Library: skills go-conventions (as Claude skills); scripts run-tests in …`.
- **Storage** is plain files in `$UserConfigDir/runfoundry/library/` (macOS: `~/Library/Application Support/runfoundry/library/`): `skills/<name>/SKILL.md` and `scripts/<name>.yaml`. A skill folder copied from `~/.claude/skills/` works as is.
- **Checks.** Names are lowercase letters, digits and dashes. Saving or starting a workflow that names a missing skill or script fails with its name, and only agent steps may list them. Steps read the library when they run, so an edit applies to later steps, including retries.

### Titles in the history

Chats and runs name themselves in the sidebar.

- A chat starts with the beginning of its first message as its title; a run starts with the beginning of its brief. Runs used to show only the workflow ID.
- In live mode (`-live`), a short AI-written title (3–6 words, in the language of the text) replaces it a few seconds later: for a chat after its first reply, for a run as soon as it starts. Later messages don't rename a chat.
- Titles come from the fastest configured provider with a cheap model: Claude `haiku` at low effort, else Codex at low effort, else Antigravity `gemini-4-neon-low`. Each takes about 2–3 seconds and runs in the background, so it never delays a reply or a step. If it fails, the first title stays.
- Demo mode keeps the first-message or brief title.

### Time estimates

The run page estimates how long steps take, from earlier runs of the same workflow:

- A step that hasn't started shows `~2m 10s`: the median duration of its last 10 succeeded attempts. A median ignores the odd slow run. Hover to see how many runs it comes from.
- A running step shows `1m 05s / ~2m 10s` and a thin progress bar, which turns amber once the step takes 1.5× longer than usual.
- The run header shows the time left, such as `~3m 20s left`: the longest chain of unfinished steps through their `needs`, so parallel steps count once. It shows `≥` when some steps have no history yet.
- Steps match by ID, so renaming a step starts its history over. Failed and canceled attempts don't count. `GET /api/workflows/{id}/estimates` returns the numbers.

### Workspace folder

A run can use a local folder as its **workspace**, chosen with **Choose folder…** on the New Run form, or in New chat once a workflow is selected. The workflow itself doesn't name a folder, so it stays reusable across projects.

- Every step of the run, including parallel agents, runs with the workspace as its working directory. Agents can **read** files there but not change them: Claude gets only its `Read`, `Glob` and `Grep` tools, and Codex runs in its read-only sandbox. Antigravity runs there with its own `--sandbox` setting; whether it reads files in print mode is not verified yet.
- The path is stored with the run and shown on the run page. Retry and Continue reuse it.
- If the folder is moved or deleted, Retry and Continue refuse with the saved path instead of running somewhere else. A step that is about to start when the folder disappears fails with the same message.
- Without a workspace, each step runs in its own temporary folder, which is deleted afterwards. A workspace is never deleted.
- **In live mode**, a run that has AI steps but no workspace gets a **run folder** instead: `~/ai-workflow-runner/runs/<run-id>`. If the run has a GitHub repository, the folder is a clone of it (`gh repo clone`, empty repositories too), so agents can commit and push. Every step of the run shares the folder, it is kept afterwards, and the run page shows it as the run's workspace. A failed step's work is therefore never lost: **Retry**, **Retry step** and **Continue** pick up the same folder. An older run without a folder gets one the next time it is retried or continued. Delete run folders you no longer need yourself.

#### Full access (agents can write and run commands)

`runfoundry` / `runfoundry start` and `make run-live` (and **Server (live)** in VS Code) start the app with `-live -full-access`, so agents can change code: edit files, run `git`, tests and package managers, and push. Use `runfoundry restart --no-full-access` or `make run-live-readonly` for the read-only sandbox. With full access every provider runs without its sandbox or permission checks:

| Provider | Default | With `-full-access` |
| --- | --- | --- |
| Claude | no tools, or `Read,Glob,Grep` in a workspace | all tools, `--dangerously-skip-permissions` |
| Codex | `--sandbox read-only` | `--dangerously-bypass-approvals-and-sandbox` |
| Antigravity | `--sandbox` | `--dangerously-skip-permissions`, no sandbox |

- It applies to **every** run and chat until the app restarts. Agents act as your user account: they can change or delete any file you can, use the network, and use your signed-in `git`/`gh`.
- Choose the repository as the workspace; without one, steps work in a temporary folder that is deleted afterwards, so their changes are lost.
- Only run workflows you wrote or have read. Prompt text from pull requests, Jira issues or files can steer an agent that has full access.
- `-full-access` requires live mode (or `-provider`, where it stays off unless given). `-live=false` turns the default full access off.
- The CLI output and `runfoundry status` always show whether full access is enabled; `--no-full-access` survives `restart`.
- With full access, binding to a non-loopback address requires an auth token.

### GitHub steps

A step with `provider: github` runs a GitHub **action** with the GitHub CLI (`gh`) instead of asking an AI. Its output is Markdown that later steps use like any other output.

| Action | Fields | Output |
| --- | --- | --- |
| `read_pull_request` | `repo?`, `number?` | Title, state, branches, description, changed files, comments and the diff (cut at 200 KiB) |
| `create_issue` | `repo?`, `title`, `body?`, `labels?` | `Created issue #N in owner/repo: URL`, the title and body |
| `create_pull_request` | `repo?`, `title`, `head`, `base?`, `body?`, `labels?`, `draft?` | `Created pull request #N in owner/repo: URL`, the branches and body |
| `close_issue` | `repo?`, `number`, `reason?` | `Closed issue #N in owner/repo: URL` |
| `close_pull_request` | `repo?`, `number` | `Closed pull request #N in owner/repo: URL` |

There is no merge or delete action.

```yaml
steps:
  - id: pr
    provider: github
    action: read_pull_request      # number omitted: asked when the run starts
  - id: review
    provider: claude
    prompt: "Find bugs in this pull request:\n\n{{ steps.pr.output }}"
    needs: [pr]
  - id: file_bugs
    provider: github
    action: create_issue
    title: "Bugs found in review: {{ input.brief }}"
    body: "{{ steps.review.output }}"
    labels: [bug]
    needs: [review]
```

- `title`, `body`, `head` and `base` may use `{{ input.brief }}` and `{{ steps.<id>.output }}`. Titles are joined onto one line and cut at 256 characters, bodies at GitHub's 65,536. Bodies go to `gh` on stdin.
- `repo` is optional. Without it, the New Run form and New chat show **Choose repository…**, a GitHub tab next to the local folder picker. `read_pull_request` without `number` asks for one and suggests the open pull requests.
- `create_pull_request` opens a pull request from a branch that is **already pushed**; `base` defaults to the repository's default branch.
- `close_issue` and `close_pull_request` need a fixed `number`; it is never asked when the run starts. `reason` is `completed` (the default) or `not planned`. A pull request is closed without merging, and its branch is kept. Closing something already closed succeeds, so a retry is safe; closing a merged pull request fails.
- **No duplicates on retry.** A retried `create_issue` first looks for an open issue by the signed-in user with the same title and reuses it. `create_pull_request` reuses the pull request already open for the same branch.
- **Demo mode** (without `-live`) still reads from GitHub but changes nothing: write steps output what they would have created or closed.
- Before a run that writes, the New Run form and New chat show which steps will create what, and where.
- The repository and pull request numbers are stored with the run and shown on the run page.
- `gh` must be installed and signed in (`gh auth login`); writes happen as that account. Without it, the picker says so and starting the run fails with `503`.
- In the workflow editor, choose **github** under **Runs with**, then an **Action**.

### Jira steps

A step with `provider: jira` reads or writes Jira through its REST API instead of asking an AI. Its output is Markdown that later steps use like any other output.

**Connect Jira once.** Set these environment variables before starting the app, then restart it:

| Variable | Value |
| --- | --- |
| `JIRA_URL` | Your site, such as `https://your-site.atlassian.net` (must be `https`) |
| `JIRA_EMAIL` | The email of your Atlassian account |
| `JIRA_API_TOKEN` | An API token from <https://id.atlassian.com/manage-profile/security/api-tokens> |

For Jira Data Center, leave `JIRA_EMAIL` empty and set `JIRA_API_TOKEN` to a personal access token. The token stays in the server's environment: it is never stored, logged or sent to the browser. Steps act as that account, with its permissions.

| Action | Fields | Output |
| --- | --- | --- |
| `read_issue` | `issue?` | Key, summary, URL, type, status, priority, people, labels, description (cut at 100 KiB) and the 30 newest comments |
| `create_issue` | `project?`, `title`, `body?`, `issue_type?`, `labels?` | `Created Jira issue ABC-12 in ABC: URL`, the summary and description |
| `add_comment` | `issue?`, `body` | `Commented on Jira issue ABC-1: URL` and the comment |

Nothing transitions, edits or deletes issues.

```yaml
steps:
  - id: ticket
    provider: jira
    action: read_issue             # issue omitted: asked when the run starts
  - id: plan
    provider: claude
    prompt: "Plan the work for this ticket:\n\n{{ steps.ticket.output }}"
    needs: [ticket]
  - id: reply
    provider: jira
    action: add_comment            # comments on the issue given at start
    body: "{{ steps.plan.output }}"
    needs: [plan]
```

- `title` (the summary) and `body` (the description or comment) may use `{{ input.brief }}` and `{{ steps.<id>.output }}`. Summaries are joined onto one line and cut at 255 characters; descriptions and comments at Jira's 32,767. Text is sent as-is, so Markdown shows as plain text in Jira.
- `project` is optional. Without it, the New Run form and New chat show a **Jira project** list. `read_issue` and `add_comment` without `issue` ask for an issue key such as `ABC-123`.
- `issue_type` defaults to `Task`; it must be a type the project has, such as `Bug` or `Story`.
- **No duplicates on retry.** A retried `create_issue` first looks for an issue you reported in the project in the last 7 days with the same summary. A retried `add_comment` looks for your comment with the same text on that issue.
- **Demo mode** (without `-live`) still reads from Jira but creates nothing.
- Before a run that writes, the form says which steps will create what, and where. The project and issue keys are stored with the run and shown on the run page.
- A workflow run by a **Run workflow** step uses the parent run's Jira project; its issue keys are asked under IDs such as `a/ticket`.
- Without the variables, the form shows what to set, and starting a run with Jira steps fails with `503`.
- In the workflow editor, choose **jira** under **Runs with**, then an **Action**.

### Signal steps

A step with `provider: signal` sends a Signal message through a [signal-cli](https://github.com/AsamK/signal-cli) daemon that you install, register and run yourself. RunFoundry talks to it over its HTTP JSON-RPC API (`/api/v1/rpc`, `/api/v1/check`); it never starts, installs or ships signal-cli.

**Connect Signal once.** Start the daemon, set these variables, then restart the app:

```bash
signal-cli -a +15551234567 daemon --http=127.0.0.1:8080
export SIGNAL_CLI_URL=http://127.0.0.1:8080
export SIGNAL_CLI_ACCOUNT=+15551234567   # optional with a single-account daemon
```

| Variable | Value |
| --- | --- |
| `SIGNAL_CLI_URL` | The daemon's `http` or `https` address. Empty leaves Signal off |
| `SIGNAL_CLI_ACCOUNT` | Optional account in international form; sent as `account` with every request |
| `SIGNAL_ATTACHMENTS_DIR` | Optional folder Signal steps may attach files from. The daemon must read it at the same path (same host). Empty refuses every attachment |

A missing or malformed value never stops the app: it is reported on the Integrations page and when a Signal step is used. Nothing contacts the daemon at startup.

| Action | Fields | Output |
| --- | --- | --- |
| `send` | `message`, and `group_id` or `recipient` (not both); optional `attachments` | `{"timestamp": 1781600000000, "target": "group", "dryRun": false}` |

```yaml
steps:
  - id: report
    provider: claude
    prompt: "Summarize: {{ input.brief }}"
  - id: notify
    provider: signal
    action: send
    needs: [report]
    group_id: "{{ input.group_id }}"   # or omit: the group is chosen when the run starts
    message: |
      Workflow completed.

      {{ steps.report.output }}
  - id: page
    provider: signal
    action: send
    recipient: "+15559876543"           # a phone number or Signal account UUID
    message: "Done: {{ input.brief }}"
    attachments: [reports/summary.pdf]  # relative to SIGNAL_ATTACHMENTS_DIR
```

- `message` may use `{{ input.brief }}` and `{{ steps.<id>.output }}`; it is cut at 2,000 characters. `group_id` is a base64 group ID, kept exactly (`+`, `/` and `=` included).
- **Previews by default.** A message is really sent only when the app runs with `-live` *and* the run was started with `signalAllowWrites: true`. Otherwise the step checks the message and outputs `"dryRun": true` without contacting the daemon. Demo mode also wraps the client so it cannot send.
- **No duplicates.** Signal steps are never retried automatically, whatever `retries` says. When a send may have gone through (a timeout, a cancel or pause mid-send, a restart mid-send, a broken reply, a reply without a valid send timestamp in Unix milliseconds or without recipient results, or results of a type RunFoundry does not recognise) the attempt is marked `deliveryUnknown`, and **Retry**, **Continue**, **Resume** and retrying an earlier step refuse to run it again. A Signal step that already sent keeps its result when an earlier step is retried (the steps after it still wait for the retried step), and a later **Retry** does not send it again. A send is a definite failure, which may be retried without confirmation, only when every recipient reports a known signal-cli failure (`NETWORK_FAILURE`, `UNREGISTERED_FAILURE`, `IDENTITY_FAILURE`, `RATE_LIMIT_FAILURE`, `PROOF_REQUIRED_FAILURE`). A preview cut off by a restart sent nothing and is not marked uncertain.
- **Partial delivery.** When some recipients got the message and others failed, the step succeeds and counts as sent: its output adds `"recipients"` and `"failed"` counts and its log warns. It is never resent automatically; resending (with confirmation) goes to the whole group again, including those who already got it. "Sent" means the daemon accepted the message, not that every member received it.
- **Resending needs confirmation.** Retrying a Signal step that sent, or may have sent, its message in a run allowed to send live asks you to confirm in the UI; the API refuses it with `409` unless the request has `resendSignal=true` (`POST /api/runs/{id}/retry?step=notify&resendSignal=true`). This applies while the run is still running too. `resendSignal` must be `true` or `false` and needs `step`; anything else is a `400`. Confirming a resend never grants writes: a run started without `signalAllowWrites` still only previews.
- Outputs, logs and errors never contain the message, the recipient or raw daemon replies.
- **Attachments** are file names relative to `SIGNAL_ATTACHMENTS_DIR` (at most 10, each up to 100 MB). Absolute paths, `..`, and symbolic links that lead outside the folder are refused, and so is any attachment when the folder is not set. Files are sent by their resolved path, so the daemon must be able to read the folder at the same path. There is no upload page: put the files there yourself. Files are checked when the step starts and read by the daemon a moment later, so anyone who can write to the folder can swap a file in between: give write access to the folder only to people trusted to send its contents. Refusals name the attachment, never the folder's path.
- Signal steps inside a **Run workflow** step use that instance's brief and step outputs, like prompts do.
- **Compatibility.** The request and reply formats follow signal-cli's documented JSON-RPC API (`send` returns `timestamp` and per-recipient `results`). The baseline is signal-cli 0.13 (`send` reply `{"timestamp":…,"results":[{"recipientAddress":{…},"type":"SUCCESS"}]}`); the tests use fixtures of that shape against a fake daemon only, and no live daemon has been tested. Check a test send against your signal-cli release before relying on live sends.
- **Known limitation.** If the app stops after the daemon accepted a message but before the result was saved, the attempt is restored as `deliveryUnknown` (never resent silently), but the run cannot tell whether it was sent.
- **Downgrades.** Older RunFoundry versions refuse to start when the workflows folder has a workflow with Signal fields (`group_id`, `recipient`, `message`, `attachments`), because they read workflow YAML strictly. Remove or move those workflows before downgrading. Stored runs need no migration either way.
- The API token check answers `401` for a missing or wrong token; there is no separate `403`.

### Running a workflow inside another

A step can run a whole saved workflow, like a reusable GitHub Actions workflow. In the editor, use **Add step → Run workflow**, pick a workflow, and optionally give it a brief.

```yaml
steps:
  - id: plan
    provider: claude
    prompt: "Plan two angles for: {{ input.brief }}"
  - id: take_a
    uses: summarize                    # a saved workflow's ID
    with:
      brief: "Angle A of {{ steps.plan.output }}"
    needs: [plan]
  - id: take_b
    uses: summarize                    # no with: gets this workflow's brief
    needs: [plan]
  - id: compare
    provider: claude
    prompt: "Compare:\n{{ steps.take_a.output }}\n---\n{{ steps.take_b.output }}"
    needs: [take_a, take_b]
```

- `with.brief` is the only input. It may use `{{ input.brief }}` and the outputs of steps the Run workflow step needs. Without it, the child gets the parent's brief.
- The step's output, `{{ steps.<id>.output }}`, is the child's combined result in the same Markdown as **Download Markdown**: `# <workflow>` and a `## <step>` section per step.
- **One run.** When a run starts, each Run workflow step is replaced by the child's steps, named `<step>/<child step>` (for example `take_a/outline`), then a step with the original ID that combines them. The child's first steps wait for what the Run workflow step waited for. Calling the same workflow twice gives two independent sets of steps, which run in parallel when their needs allow.
- The child's steps use the run's local folder and GitHub repository. Pull request numbers for its `read_pull_request` steps are asked on the start form, keyed `<step>/<child step>`.
- **Snapshot.** The run stores the expanded steps. Editing the child changes later runs only; Retry and Continue keep the version the run started with. Retry resumes unfinished steps, including inside a child, and keeps the outputs of steps that succeeded. Cancel stops the child's running steps.
- **Checks.** Saving refuses a missing workflow, an input other than `brief`, a reference to a step that is not needed, and loops such as `a → b → a`; the error shows the path. A workflow that another one runs cannot be deleted. Nesting is limited to 8 levels and 1,000 steps in all.
- On the run page, a Run workflow step is a card with **N steps of <workflow>**, which expands to the child's steps; it opens on its own while they run or after one fails.
- The editor's AI chat knows the saved workflows and uses `uses` when asked to reuse one.

### Inputs, modes and agents *(planned)*

```yaml
version: 2
id: boxing-lesson
name: Boxing lesson video
description: Brief → outline → script → Google Flow scene prompts
mode: orchestrated            # or: sequential

inputs:                       # generates the run form
  - { name: brief,    type: textarea, label: Lesson brief, required: true }
  - { name: level,    type: select,   label: Level, options: [beginner, intermediate], default: beginner }
  - { name: minutes,  type: number,   label: Length (minutes), min: 5, max: 60, default: 30 }

orchestrator:
  provider: claude
  goal: |
    Produce a {{ input.minutes }}-minute {{ input.level }} boxing lesson
    with one Google Flow prompt per scene.
  max_steps: 8
  timeout: 15m

agents:
  - id: outline
    provider: codex
    description: Writes a lesson outline from a brief
    prompt: "{{ orchestrator.input }}"
  - id: script
    provider: claude
    description: Turns an outline into a scene-by-scene script
    prompt: "{{ orchestrator.input }}"
  - id: scenes
    provider: antigravity
    description: Converts a script into Google Flow prompts
    approval: true
    prompt: "{{ orchestrator.input }}"
```

In `sequential` mode the `agents` list runs in order, and each agent's `prompt` uses `{{ input.* }}` and `{{ steps.<id>.output }}` as it does today. Input types: `text`, `textarea`, `select`, `number`, `checkbox`, `file` (text files only).

Every save is checked before it is stored: input names are unique, every agent references a known provider, templates refer only to existing inputs and steps, and limits are within bounds.

## Data model

```mermaid
erDiagram
    WORKFLOWS ||--o{ WORKFLOW_VERSIONS : "has"
    WORKFLOW_VERSIONS ||--o{ RUNS : "snapshot used by"
    RUNS ||--o{ ATTEMPTS : "has"
    RUNS ||--o{ PLAN_DECISIONS : "orchestrator log"

    WORKFLOWS {
        text id PK "slug, e.g. boxing-lesson"
        text name
        text description
        int current_version
        bool archived
        timestamptz updated
    }
    WORKFLOW_VERSIONS {
        text workflow_id PK, FK
        int version PK
        jsonb spec "inputs, mode, agents, orchestrator"
        timestamptz created
    }
    RUNS {
        text id PK
        text workflow_id FK
        int workflow_version FK
        jsonb inputs "form values"
        text state "queued, running, waiting_approval, succeeded, failed, canceled, interrupted"
        jsonb data "snapshot (today's format)"
        timestamptz created
    }
    ATTEMPTS {
        text run_id PK, FK
        int sequence PK
        jsonb data "agent, state, prompt, output, error"
    }
    PLAN_DECISIONS {
        text run_id PK, FK
        int sequence PK
        jsonb decision "action, agent, input, reason"
        timestamptz created
    }
```

`runs` (`id, created, data`; the run snapshot, including its title, in `data`), `attempts` (`run_id, sequence, data`) and `chats` (`id, provider, title, created, updated, data`; messages in `data`) exist today. Workflows are YAML files for now; `workflows`, `workflow_versions` and `plan_decisions` are planned. Moving `state` and `inputs` out of the `data` JSON into their own columns makes filtering the history list cheap.

## Code layout

```
cmd/server/                 entry point: commands (start, stop, restart, status, logs) → config → service / application
config/                     commands, flags, environment and previous-start precedence; Signal environment
internal/application/       composition root: wires adapters to services
internal/domain/
  entity/                   Definition, Step, Run, Attempt, Chat, Estimate, GitHub, Jira and Signal inputs; Workflow, Pipeline (orchestrator stubs)
  ports/                    Provider (+ workspace and model context), repositories, RunService, ChatService, WorkflowService, GitHub, Jira, Signal, StateryService (stub)
  services/                 RunService (runs, retries, estimates, titles), compose (Run workflow steps), GitHub,
                            Jira and Signal steps, ChatService, WorkflowService, Runner, Titler, workspace checks; strategy (orchestrator stub)
internal/adapters/
  http/                     server; handler/: JSON API, SSE, folders, GitHub, Jira, Signal, workflow drafting, static files
  aiprovider/               CLI providers (sandbox, full access, model flags), demo provider, availability checks
  github/                   gh CLI client and its dry-run wrapper
  jira/                     Jira REST client and its dry-run wrapper
  signal/                   signal-cli HTTP JSON-RPC client and its dry-run wrapper
  library/                  file-backed skills and scripts library
  database/                 models (stored JSON format), provider (connection, schema, migrations, single-instance lock)
  repository/               Postgres repositories for runs and chats
  yaml/                     workflow files: strict loader, saving your edits
  service/                  background service: detached start, OS lock, control socket, metadata, redacted rotating logs
web/                        Vue 3 + Vite app
  src/views/                dashboard, chats (home), chat, workflows catalog, new run, runs, run, library, agents, providers, integrations, artifacts
  src/components/           step list, workflow editor, workspace / GitHub / Jira pickers, chat composer (with file attachment), settings
  src/stores/               sidebar chats and runs, settings
  src/lib/                  parallel step grouping, prompt file attachment helper
  src/api/                  typed API client with an EventSource wrapper
  dist/                     build output, embedded into the binary (only .gitkeep committed)
  embed.go                  go:embed of dist
workflows/                  bundled workflow YAML files (embedded)
docs/                       architecture, API, migrations, deployment, ADRs
```

Today's stubs map to the plan as follows: `StateryService.Plan/Execute` becomes the **Orchestrator**, `entity.Pipeline` becomes the **Plan**, and `entity.Workflow` (with `NextStep` / `Parrallel`) becomes the versioned workflow spec. Renaming them to `Orchestrator` and `Parallel` during that work would make the code easier to search.

## Roadmap

| Phase | Scope | Done when |
|---|---|---|
| 0 — Vue + JSON API ✅ | `web/` Vite app embedded in the binary, `/api` endpoints for today's features, Makefile targets, HTML templates removed | Today's flow (start, follow, cancel, retry, export) works in the Vue app from one binary |
| 1 — Catalog, forms and live runs | Catalog page ✅, SSE run and chat pages ✅, attach file as prompt ✅; `inputs:` in YAML, form generated from inputs, `{{ input.<name> }}` in prompts, several runs at once with a queue and provider limits | A workflow with 3 input types starts from its generated form, its run page updates without reloading, and 5 started runs execute 3 at a time with the rest queued |
| 2 — Workflows in Postgres | `workflows` + `workflow_versions` tables, YAML import, runs pin a version | Editing a workflow creates version N+1, and old runs still show version N |
| 3 — Workflow editor | Form editor with drag-and-drop layout, AI drafting chat and server-side validation ✅; versions and archive (with phase 2) | A new workflow is created without touching files ✅ |
| 4 — Orchestrator | `mode: orchestrated`, decision schema, validation and repair, budgets, `plan_decisions` log, resume after restart | Orchestrated boxing lesson finishes, and a forced bad decision is rejected and repaired |
| 5 — Checkpoints and parallel | `approval: true` pauses; parallel agent calls ✅ (`needs`) | A run waits for approval, then continues; two independent agents run at once ✅ |

Built outside these phases: workflows that run other workflows (`uses:`), reusable Skills & Scripts library, GitHub and Jira steps, attach-file-as-prompt (UI + CLI), workspace folder and full access, per-step model and effort, automatic retries and **Retry step**, pause/resume & session continuation, AI-written titles, and time estimates. (Community workflow marketplace is intentionally disabled for this release.)

## Decisions

| # | Question | Decision | Reason |
|---|---|---|---|
| 1 | Who uses it | One local user, no login | It runs on the user's own Mac with the user's own CLI sign-ins |
| 2 | Orchestrator | Own engine on Postgres, orchestrator agent on the signed-in `claude` CLI, provider configurable per workflow | No API key, no extra servers. Temporal is not used (see [the orchestrator agent](#the-orchestrator-agent-planned)) |
| 3 | Several runs at once | Yes: `-max-runs 3`, `-provider-limit 2`, extra runs are queued | See [Running several runs at once](#running-several-runs-at-once-planned) |
| 4 | Workflow editor | A form editor with drag-and-drop layout and an AI drafting chat that writes YAML; workflows stay YAML files | Easier than hand-writing YAML, and the files stay easy to review in git |
| 5 | Web UI | Vue 3 + Vite + TypeScript, Vue Router, Pico CSS, embedded in the Go binary | Small download and few dependencies |
| 6 | Agent permissions | `runfoundry start` defaults to full access, which turns off every CLI's sandbox and permission checks for the whole app; `--no-full-access` opts out and survives restarts; off loopback it needs an auth token | Coding workflows need to edit and run commands; asking per command would stall unattended runs, and only Claude can ask at all |
