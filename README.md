# AI Workflow Runner

A local app for running multi-step AI work. You pick a workflow from a catalog, fill in its form, and the app runs the steps with the AI CLIs you are already signed in to (Codex, Claude Code, Antigravity). Each step's output can feed the next step. Every run is stored in Postgres, so you can follow progress, retry a failed step, and export the result.

> **Status.** Sequential workflows from YAML files and the Vue web UI (phase 0) work today. User-configurable workflows, generated forms, and the orchestrator agent are **planned**. This README describes both. Sections marked *(planned)* are not built yet.

## Contents

- [Quick start](#quick-start)
- [Concepts](#concepts)
- [How a run works](#how-a-run-works)
- [Running several runs at once](#running-several-runs-at-once-planned)
- [System architecture](#system-architecture)
- [Web UI (Vue)](#web-ui-vue)
- [HTTP API](#http-api)
- [Live updates (SSE)](#live-updates-sse-planned)
- [The orchestrator agent](#the-orchestrator-agent-planned)
- [Configuring a workflow](#configuring-a-workflow)
- [Data model](#data-model)
- [Code layout](#code-layout)
- [Roadmap](#roadmap)
- [Decisions](#decisions)

## Quick start

Requirements: Go 1.27+, Postgres 15+ running locally. To use real providers, install their CLIs and sign in to them. Node.js 22+ is needed only to build or develop the web UI; the finished binary contains the UI and does not need Node.

```sh
make db-create        # create the ai_workflow_runner database once
make run              # demo mode, sample responses, http://127.0.0.1:7340
make check-providers  # see which CLIs are installed and signed in
make run-live         # use the real CLIs
```

Working on the web UI:

```sh
make run              # terminal 1: Go API on :7340
make web-dev          # terminal 2: Vite dev server with hot reload on :5173
make build            # builds the UI, then the single Go binary with the UI inside
```

| Setting | How to set it | Default |
|---|---|---|
| Database | `-db` flag or `DATABASE_URL` | `postgres://localhost:5432/ai_workflow_runner?sslmode=disable` |
| Port | `-port` / `make run PORT=7341` | `7340` |
| Workflow files | `-workflows ./workflows` / `make run-dev` | workflows bundled into the binary |

Demo and live runs are stored in separate schemas, `demo` and `live`. Run `make help` to list all targets. The **Run and Debug** panel in VS Code has the same launch modes.

## Concepts

| Term | Meaning |
|---|---|
| **Provider** | A way to get text from an AI, such as the `codex`, `claude` or `agy` CLI, or the demo stub. Interface: `Generate(ctx, prompt) → text`. |
| **Agent** *(planned)* | A named role in a workflow, for example "script writer". It combines a provider, an instruction template and a timeout. |
| **Workflow** | A reusable template: what the form asks for (inputs), which agents are available, and how they run. Each saved change creates a new **version**. |
| **Mode** | `sequential`: steps run in a fixed order, except that steps with `needs` run as soon as the steps they need succeed, so independent agents run in parallel (today; see [Parallel agents](#parallel-agents)). `orchestrated` *(planned)*: an orchestrator agent decides which agent runs next. |
| **Run** | One execution of one workflow version with the user's form input. It stores a snapshot of the workflow, so later edits to the workflow do not change past runs. States: `queued` *(planned)*, `running`, `waiting_approval` *(planned)*, `succeeded`, `failed`, `canceled`, `interrupted`. |
| **Attempt** | One try of one step in a run, with its output or error. A retry adds a new attempt. |
| **Chat** | A free-form conversation with one provider, outside any workflow. Each reply gets the conversation so far as a transcript; the oldest turns are dropped past 1 MiB. Chats reply independently of runs and of each other, one reply at a time per chat. |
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
    UI->>API: POST /api/runs {workflow, version, inputs}
    API->>RS: Start(workflow, inputs)
    RS->>DB: Save run (state=running, workflow snapshot)
    API-->>UI: 201 {id}
    UI->>UI: Router → /runs/{id}
    UI->>API: GET /api/runs/{id}/events (EventSource, SSE)
    API->>RS: Subscribe(run id)
    API-->>UI: event: snapshot (current run state)
    loop until finished, failed or canceled
        alt mode = sequential
            RS->>RS: next step from the YAML order (none left → finished)
        else mode = orchestrated
            Note over RS,O: Orchestrator runs here: once at start,<br/>then after every successful step
            RS->>O: Next(goal, inputs, outputs so far)
            O-->>RS: call_agent X with input Y, or finish
            RS->>DB: Save plan decision
            RS-->>UI: event: decision (via API stream)
        end
        RS->>DB: Save attempt (running)
        RS-->>UI: event: attempt (running)
        Note over O: Idle while the agent runs
        RS->>P: Generate(prompt)
        P-->>RS: output or error
        RS->>DB: Save attempt (succeeded / failed)
        RS-->>UI: event: attempt (succeeded / failed)
    end
    RS-->>UI: event: state (finished / failed / canceled)
    API-->>UI: Server closes the stream
    Note over RS,O: On Retry, the loop restarts and the orchestrator<br/>is asked again with the failure as context.<br/>The run page opens a new stream.
```

Events are saved to Postgres **before** they are pushed, so the stream never shows something the database does not have. The live-update rules are in [Live updates (SSE)](#live-updates-sse-planned).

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
        EDIT["Workflow editor (planned)"]
        RUNV["Run page: progress, retry, export"]
    end

    subgraph App["Go binary (one process, one port)"]
        STATIC["Static files<br/>web/dist via go:embed"]
        HTTP["JSON API<br/>/api/*"]
        SSE["SSE endpoint<br/>/api/runs/{id}/events"]
        subgraph Domain
            RS["RunService<br/>run lifecycle, retry, cancel"]
            WS["WorkflowService (planned)<br/>CRUD, versions, validation"]
            ORC["Orchestrator (planned)<br/>plan → act → observe"]
            RUN["Runner<br/>provider lookup"]
            BUS["Run events (planned)<br/>in-process publish / subscribe"]
        end
        REPO["Repositories"]
        AIP["AI provider adapters"]
        YAML["YAML loader<br/>seeds bundled workflows"]
    end

    PG[("Postgres<br/>workflows, runs, attempts, plans")]
    CLI["codex / claude / agy CLIs"]
    CLOUD(("Provider clouds"))

    STATIC -. "index.html, JS, CSS" .-> Browser
    CAT & FORM & EDIT --> HTTP
    RUNV -- "actions" --> HTTP
    SSE -. "live events" .-> RUNV
    HTTP --> RS & WS
    RS -- "after each save" --> BUS
    BUS --> SSE
    RS --> ORC
    RS --> RUN
    ORC --> RUN
    RUN --> AIP --> CLI --> CLOUD
    RS & WS --> REPO --> PG
    YAML --> WS
```

The browser loads the Vue app and calls the API from the same address and port, so there is no CORS setup. The code follows a ports-and-adapters (hexagonal) layout. The domain (`internal/domain`) depends only on the standard library. It talks to Postgres, the CLIs and HTTP only through interfaces in `internal/domain/ports`.

## Web UI (Vue)

The UI is a Vue 3 single-page app in `web/`, built with Vite and TypeScript. It replaced the Go HTML templates. The build output, `web/dist`, is embedded into the Go binary with `go:embed`, so the app still ships as **one binary on one port**.

| Screen | Route | Purpose |
|---|---|---|
| Chat (home) | `/` | Default screen. A **Workflow** dropdown: *None* starts a chat with the chosen provider; a workflow starts a run with the message as its brief. Lists recent chats |
| Catalog | `/workflows` | List workflows, recent runs |
| New run | `/workflows/:id/run` | Run form; a single brief today, generated from the workflow's `inputs` in phase 1 |
| Chat | `/chats/:id` | Conversation; Enter sends, Stop cancels the reply in progress. Polls every second while a reply is pending |
| Run | `/runs/:id` | Steps and attempts, Cancel / Retry / Export; orchestrator decisions and Approve later. Polls every 1.5 s while running until SSE lands in phase 1 |
| Editor *(planned)* | `/workflows/:id/edit` | Edit, validate and version a workflow (phase 3) |

How it is served and built:

- **Serving.** Go serves `/api/*` itself. Any other path returns a file from `web/dist`, or `index.html` so Vue Router can handle the route.
- **Building.** `make build` runs `npm ci && npm run build` in `web/`, then `go build`. `web/dist` is not committed, only `web/dist/.gitkeep`, so a plain `go build` still works; the server then answers UI paths with "UI not built, run `make web-build`".
- **Development.** `make web-dev` starts Vite on port 5173 with hot reload. Vite forwards `/api` (including the SSE stream) to the Go server on port 7340, with `changeOrigin` on so Go's host check passes.
- **Libraries.** Kept small on purpose:
  - Vue Router for screens. No state library: each screen loads its data from the API, and the run screen keeps the SSE state.
  - [Pico CSS](https://picocss.com) (about 10 KB) styles plain HTML forms, tables and buttons, plus a little scoped CSS per component. No component library.
  - CodeMirror 6 with YAML support for the editor, loaded only on the editor screen *(planned)*.
- **Security.** The Content-Security-Policy is `default-src 'self'; img-src 'self' data:; connect-src 'self'; frame-ancestors 'none'; base-uri 'none'`: no inline scripts and no third-party hosts. `data:` images are allowed because Pico CSS draws its spinner and form icons as inline SVG. Go's cross-origin protection and host check stay on all `/api` routes. Requests that change state are `POST` with a JSON body.

## HTTP API

JSON over HTTP, used only by the Vue app on the same origin. Errors return `{"error": "message"}` with a 4xx or 5xx status. Rows marked *(planned)* are not built yet.

| Method | Path | Purpose |
|---|---|---|
| `GET` | `/api/info` | App mode and chat providers: `{live, providers}` |
| `GET` | `/api/workflows` | Catalog: id, version, steps; name, description and mode later |
| `GET` | `/api/workflows/{id}` | One workflow; `inputs` for the form in phase 1 |
| `POST` | `/api/workflows` | Create a workflow (phase 3, *planned*) |
| `PUT` | `/api/workflows/{id}` | Save a new version (phase 3, *planned*) |
| `POST` | `/api/workflows/validate` | Check a spec without saving it (phase 3, *planned*) |
| `GET` | `/api/runs` | Run history, newest first |
| `POST` | `/api/runs` | Start a run: `{workflow, inputs: {brief}, workspace?, githubRepo?, pullRequests?, jiraProject?, jiraIssues?}` → `201 {id}`; `workspace` is an optional absolute folder path; `githubRepo` is `owner/repo` and `pullRequests` maps `read_pull_request` step IDs to pull request numbers; `jiraProject` is a project key and `jiraIssues` maps Jira step IDs to issue keys; `version` added with versioned workflows |
| `GET` | `/api/folders?path=` | Subfolders of a local folder (home by default) for the workspace picker: names and paths only, hidden folders left out |
| `GET` | `/api/github/account` | The account `gh` is signed in as; `503` when `gh` is missing or signed out |
| `GET` | `/api/github/owners` | The signed-in user and their organizations |
| `GET` | `/api/github/repos?owner=&q=&page=` | Repositories of an owner, most recently updated first, filtered by `q`, 30 per page |
| `GET` | `/api/github/pulls?repo=` | Open pull requests of `owner/repo`, for the number suggestions |
| `GET` | `/api/jira/account` | The Jira user the credentials belong to, and the site; `503` when Jira is not connected |
| `GET` | `/api/jira/projects` | Projects that user can see, sorted by key |
| `GET` | `/api/runs/{id}` | Full run: state, brief, steps (with resolved `needs`), attempts, `blocked` and `continuable` step IDs; decisions later |
| `GET` | `/api/runs/{id}/events` | SSE stream of run changes *(planned)* |
| `POST` | `/api/runs/{id}/cancel` | Cancel the active run → `204` |
| `POST` | `/api/runs/{id}/retry` | Retry a failed or interrupted run → `204`. Steps that succeeded keep their output; every unfinished step runs again |
| `POST` | `/api/runs/{id}/continue` | Finish stopped steps from their partial output → `204`. `?step=<id>` continues one step; other unfinished steps start over |
| `POST` | `/api/runs/{id}/approve` | Continue a run waiting for approval (phase 5, *planned*) |
| `GET` | `/api/runs/{id}/export` | Download the result as Markdown |
| `GET` | `/api/chats` | Chats, most recently active first |
| `POST` | `/api/chats` | Start a chat: `{provider, content}` → `201 {id}` |
| `GET` | `/api/chats/{id}` | Chat with its messages and `pending` |
| `POST` | `/api/chats/{id}/messages` | Send `{content}` → `202`; the reply is generated in the background, `409` while one is pending |
| `POST` | `/api/chats/{id}/cancel` | Stop the reply in progress → `204` |
| `GET` | `/api/providers` | Installed providers and sign-in status *(planned)* |

## Live updates (SSE) *(planned)*

The run page receives changes from the server through Server-Sent Events. Today the run page polls `GET /api/runs/{id}` every 1.5 seconds while the run is active; SSE replaces that. The Vue run screen opens one `EventSource` and updates only the parts of the page that changed.

| Event | Sent when | Data |
|---|---|---|
| `snapshot` | The stream opens or reconnects | Full run: state, attempts, decisions |
| `decision` | The orchestrator picks the next action | Action, agent, reason |
| `attempt` | A step starts, succeeds or fails | Step, state, output or error |
| `state` | The run finishes, fails, is canceled or waits for approval | New state |

Rules:

- **Save first, then publish.** `RunService` publishes to an in-process event bus after each successful save. The SSE handler subscribes to one run. Only one app instance uses a database schema (advisory lock), so the bus does not need to cross processes. With several instances, it would move to Postgres `LISTEN/NOTIFY`.
- **Reconnects.** Each event carries an `id:`. When the browser reconnects, `EventSource` sends `Last-Event-ID`, and the server answers with a fresh `snapshot`, so missed events never matter.
- **Long-lived connections.** The SSE handler clears the server's 30-second write deadline with `http.ResponseController`, flushes after every event, and sends a `: ping` comment every 15 seconds. It closes the stream when the run reaches a final state or the server shuts down, so shutdown is not held up.
- **Slow clients.** Each subscriber has a small buffer. If it fills, that subscriber is dropped and the browser reconnects to get a new `snapshot`. A slow tab never blocks a run.
- **Actions stay plain HTTP.** Start, Cancel, Retry and Approve are normal `POST` requests. SSE only carries data from the server to the browser.
- **Security.** The stream uses the same host check as the rest of `/api`, and the CSP allows it through `connect-src 'self'`.

Later, agents can stream their text as it is generated, through an `output` event: `claude` and `agy` both have `stream-json` output modes.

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

Workflows are stored in Postgres and edited in the UI *(planned)*. YAML files in `workflows/` are imported as starting templates, which keeps them easy to review in git.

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
- **Failures.** When an agent fails, agents that do not depend on it keep running. Steps that need it are shown as blocked and the run fails once nothing else can run. **Retry** reuses every successful output and runs only the unfinished steps. **Continue** can target one agent's partial output. **Cancel run** stops every running agent.
- **Editor.** *Add parallel agent* adds a sibling with the same prerequisites. *Add step after group* adds a step that needs every agent in the group. The workflow assistant can also lay out parallel agents from a request like "have two agents answer independently, then combine their answers".

### Workspace folder

A run can use a local folder as its **workspace**, chosen with **Choose folder…** on the New Run form, or in New chat once a workflow is selected. The workflow itself doesn't name a folder, so it stays reusable across projects.

- Every step of the run, including parallel agents, runs with the workspace as its working directory. Agents can **read** files there but not change them: Claude gets only its `Read`, `Glob` and `Grep` tools, and Codex runs in its read-only sandbox. Antigravity runs there with its own `--sandbox` setting; whether it reads files in print mode is not verified yet.
- The path is stored with the run and shown on the run page. Retry and Continue reuse it.
- If the folder is moved or deleted, Retry and Continue refuse with the saved path instead of running somewhere else. A step that is about to start when the folder disappears fails with the same message.
- Without a workspace, each step runs in its own temporary folder, which is deleted afterwards. A workspace is never deleted.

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

`runs`, `attempts` and `chats` (`id, provider, title, created, updated, data`; messages in `data`) exist today. `workflows`, `workflow_versions` and `plan_decisions` are planned. Moving `state` and `inputs` out of the `data` JSON into their own columns makes filtering the history list cheap.

## Code layout

```
cmd/server/                 entry point, flags → config → application
config/                     command-line flags
internal/application/       composition root: wires adapters to services
internal/domain/
  entity/                   Definition, Run, Attempt, Workflow, Pipeline (plan)
  ports/                    Provider, RunRepository, RunService, WorkflowService, StateryService
  services/                 RunService + Runner (today); WorkflowService, orchestrator (stubs)
internal/adapters/
  http/                     server, JSON API handlers, SSE, static file serving
  aiprovider/               CLI providers, demo provider, availability checks
  database/provider/        Postgres connection, schema, single-instance lock
  repository/               Postgres repositories
  yaml/                     workflow file loader
web/                        Vue 3 + Vite app
  src/views/                catalog, new run, run screens (editor planned)
  src/components/           step list, state badge (input fields, decision timeline planned)
  src/api/                  typed API client (EventSource wrapper planned)
  dist/                     build output, embedded into the binary (only .gitkeep committed)
  embed.go                  go:embed of dist
workflows/                  bundled workflow YAML files (embedded)
docs/                       design notes and plan
```

Today's stubs map to the plan as follows: `StateryService.Plan/Execute` becomes the **Orchestrator**, `entity.Pipeline` becomes the **Plan**, and `entity.Workflow` (with `NextStep` / `Parrallel`) becomes the versioned workflow spec. Renaming them to `Orchestrator` and `Parallel` during that work would make the code easier to search.

## Roadmap

| Phase | Scope | Done when |
|---|---|---|
| 0 — Vue + JSON API ✅ | `web/` Vite app embedded in the binary, `/api` endpoints for today's features, Makefile targets, HTML templates removed | Today's flow (start, follow, cancel, retry, export) works in the Vue app from one binary |
| 1 — Catalog, forms and live runs | `inputs:` in YAML, catalog page, form generated from inputs, `{{ input.<name> }}` in prompts, run events + SSE run page, several runs at once with a queue and provider limits | A workflow with 3 input types starts from its generated form, its run page updates without reloading, and 5 started runs execute 3 at a time with the rest queued |
| 2 — Workflows in Postgres | `workflows` + `workflow_versions` tables, YAML import, runs pin a version | Editing a workflow creates version N+1, and old runs still show version N |
| 3 — Workflow editor | YAML editor (CodeMirror) with server-side validation and line-level errors, create, version and archive workflows | A new workflow is created without touching files |
| 4 — Orchestrator | `mode: orchestrated`, decision schema, validation and repair, budgets, `plan_decisions` log, resume after restart | Orchestrated boxing lesson finishes, and a forced bad decision is rejected and repaired |
| 5 — Checkpoints and parallel | `approval: true` pauses; parallel agent calls ✅ (`needs`) | A run waits for approval, then continues; two independent agents run at once ✅ |

## Decisions

| # | Question | Decision | Reason |
|---|---|---|---|
| 1 | Who uses it | One local user, no login | It runs on the user's own Mac with the user's own CLI sign-ins |
| 2 | Orchestrator | Own engine on Postgres, orchestrator agent on the signed-in `claude` CLI, provider configurable per workflow | No API key, no extra servers. Temporal is not used (see [the orchestrator agent](#the-orchestrator-agent-planned)) |
| 3 | Several runs at once | Yes: `-max-runs 3`, `-provider-limit 2`, extra runs are queued | See [Running several runs at once](#running-several-runs-at-once-planned) |
| 4 | Workflow editor | YAML editor with validation. No visual builder planned | Fast to build, and YAML stays easy to review in git |
| 5 | Web UI | Vue 3 + Vite + TypeScript, Vue Router, Pico CSS, CodeMirror only on the editor screen, embedded in the Go binary | Small download and few dependencies |
