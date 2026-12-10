# AI Workflow Runner — Implementation Plan

**Status:** Draft for review · 9 December 2026  
**Repository:** `ai-workflow-runner` · **Target:** Single-user macOS app

## Run the app on macOS

From the repository root, start the bundled workflow with demo responses:

~~~sh
go run ./cmd/server
~~~

Open `http://127.0.0.1:7340`, enter a lesson brief, and select **Start run**. The run page updates while the steps execute. After success, use **Download Markdown** to export the outline, script, and scene prompts for manual use in Google Flow.

To generate live responses, install the three CLIs listed below and sign in using `codex login`, `claude auth login`, and an interactive `agy` session. Then run:

~~~sh
go run ./cmd/server -check-providers
go run ./cmd/server -live
~~~

The provider check reports installed versions and available login status. Antigravity confirms authentication when a live request runs. Codex uses its CLI defaults and the existing sign-in. Live prompts and previous step outputs are sent to the selected provider. Run history is stored in Postgres. Create the database once with `make db-create`. Demo and live history use separate schemas, `demo` and `live`, in the same database.

Use `-workflows ./workflows` to load YAML files from disk, `-db postgres://user@host:5432/dbname` (or the `DATABASE_URL` environment variable) to choose a database, or `-port 7341` to change the local port. Restart the app after editing workflow files. Existing runs retain their original snapshots. An optional per-step `timeout` accepts Go durations such as `45s` or `3m`. The default is two minutes.

Build the standalone binary with `CGO_ENABLED=0 go build -o ai-workflow-runner ./cmd/server`. The binary includes the local UI and the example workflow.

## Feature-to-PR workflow

Use the terminal workflow for a repository where you want Claude to implement the backend and migrations, Antigravity to implement the frontend, and Codex to review the resulting diff. It runs in a dedicated Git worktree. The frontend stage follows Claude so it can use the API contract produced by the backend stage.

~~~sh
bash scripts/feature-pr.sh /path/to/repo main feature/notes workflows/notes-feature.md scripts/check.sh
~~~

Pass a feature brief and a shell check script that already exists in the base commit. The script runs from the root of the feature worktree. The workflow commits the backend and frontend separately, stops if checks fail, and prints the worktree and review locations. Append `--publish` to fetch the GitHub base branch, push the feature branch to `origin`, and open a PR before running the Codex review. The review is saved locally as `review.md`.

This terminal workflow requires authenticated `claude`, `agy`, and `codex` CLIs. Publishing also requires `gh` authentication and write access to the GitHub repository.

## 1. Goal

Run a repeatable sequence of AI tasks from one local app. The Go runner invokes official CLIs using the user's existing sign-ins, passes outputs between steps, and records progress so a failed step can be retried. The app and run history stay on the Mac. Each CLI sends its prompt and supplied context to its cloud provider.

The first workflow takes a boxing lesson brief and produces a script and scene prompts ready for review and manual use in Google Flow.

## 2. MVP scope

| Area | Proposed MVP |
| --- | --- |
| Trigger | Start a run manually from localhost |
| Workflow | Versioned YAML file with ordered steps and explicit output references |
| Providers | Codex, Claude Code, Antigravity CLI |
| Execution | One active run at a time. Steps run sequentially. Each has a timeout. |
| UI | Select a workflow, enter a brief, run, cancel, inspect outputs, retry from the failed step |
| Persistence | Postgres stores workflow snapshots, step attempts, final outputs and errors |
| Final deliverable | One Markdown export with the outline, script and scene prompts |

Later candidates include scheduling, parallel branches, a visual editor and a separate Google Flow video-generation integration. The first release ends at scene prompts.

## 3. Architecture

~~~mermaid
flowchart TD
    M["internal/application · composition root"] --> UI["Local HTTP adapter"]
    M --> Y["YAML adapter"]
    M --> DB["Postgres adapter"]
    M --> A["CLI provider adapters"]
    UI --> R["Workflow core"]
    Y --> R
    DB --> R
    A --> R
~~~

The arrows show Go package dependencies. The layout follows a hexagonal (ports and adapters) structure. `internal/domain/entity` holds definitions, runs, attempts and domain errors. `internal/domain/ports` declares the `Provider`, `RunRepository` and `RunService` interfaces. `internal/domain/services` implements the workflow use cases. The domain depends only on the standard library.

`cmd/server` parses flags through `config` and calls `internal/application`, which wires the adapters to the domain. Adapters live under `internal/adapters`: `http` (server and handlers), `yaml` (workflow loading), `database/provider` and `repository` (Postgres storage), and `aiprovider` (CLI and demo providers). Bundled workflows are embedded by the `workflows` package. The HTTP server listens on IPv4 loopback and uses a host check and Go's cross-origin protection on state-changing requests.

Use one Go binary with `net/http`, embedded HTML templates and small amounts of JavaScript. Poll run status in the first release. Keep parsing, execution and provider-specific output handling in separate packages. Use the pure-Go pgx driver so the binary still builds with `CGO_ENABLED=0`.

Each adapter resolves its binary, checks installed version and available login status, invokes a fixed argument list, and returns final text, exit status and a concise error. Use stdin where the provider supports it. Validate workflow fields before starting. Treat outputs as data passed to the next prompt, never as shell arguments to interpret or execute. Run each text-generation step from a dedicated working directory with provider-supported tool restrictions. Keep credentials managed by the official CLIs.

The HTTP server binds to loopback. Protect run-changing requests against cross-origin browser calls. Bound prompt and output sizes and omit raw provider traces from run history by default.

## 4. Provider verification

The single-step runner can exercise the Codex and Claude Code adapters on macOS. Install the CLIs on `PATH` and check your existing sessions with `codex login status` and `claude auth status`. Use `codex login` or `claude auth login` if you need to sign in.

~~~sh
printf '%s\n' 'Reply with only OK.' | go run ./cmd/server -provider codex
printf '%s\n' 'Reply with only OK.' | go run ./cmd/server -provider claude -timeout 30s
go run ./cmd/server -provider claude < prompt.txt > response.txt
~~~

The command reads one prompt from stdin and writes the generated text to stdout. Provider failures go to stderr. Each invocation uses a temporary working directory and defaults to a two-minute provider timeout.

| Step | CLI entry point to test | What to verify |
| --- | --- | --- |
| Outline | `codex exec` | ChatGPT sign-in is reused and final text can be captured independently of event logs |
| Script | `claude -p` | Personal Claude Code sign-in works for unattended local use under the applicable plan and terms |
| Scene prompts | `agy --input-format stream-json --output-format stream-json --mode default --sandbox` | Google sign-in is reused and the final result event contains the response |

On this Mac, Codex CLI 0.172.0 returned `OK` through the Go adapter using the existing ChatGPT sign-in. Claude Code 2.1.332 was installed and reported that sign-in was required. The Antigravity binary `agy` was absent from `PATH`. The bundled demo completed all three steps and exported Markdown. A full live boxing-lesson run still requires working Claude Code and Antigravity sessions.

- [Codex non-interactive mode](https://learn.chatgpt.com/docs/non-interactive-mode)
- [Claude Code legal and compliance](https://code.claude.com/docs/en/legal-and-compliance)
- [Antigravity CLI headless mode](https://antigravity.google/docs/cli/headless/)

## 5. Example workflow

~~~yaml
version: 1
id: boxing-lesson
steps:
  - id: outline
    provider: codex
    prompt: |
      Create a beginner boxing lesson outline from this brief.
      {{ input.brief }}
  - id: script
    provider: claude
    prompt: |
      Turn this outline into a scene-by-scene video script.
      {{ steps.outline.output }}
  - id: scenes
    provider: antigravity
    prompt: |
      Convert this script into one Google Flow prompt per scene.
      {{ steps.script.output }}
~~~

The syntax is proposed. Validation rejects duplicate step IDs, unknown providers and references to later steps. Snapshot the validated definition and brief when the run starts, so editing the YAML later does not change a retry.

## 6. Run state and recovery

| Event | Expected behavior |
| --- | --- |
| Step succeeds | Save the final output and mark the attempt successful in one transaction before starting the next step |
| Step fails or times out | Save its error and pause the run. Leave downstream steps pending. |
| User retries | Create a new attempt for the failed step and reuse previously saved outputs. Reject concurrent retry requests. |
| User cancels | Stop the active CLI process and its child processes, then mark the run canceled |
| App restarts mid-run | Mark the active run interrupted. Allow manual resume from the first unfinished step. |

Store one row per run and one row per step attempt. Status updates must account for cancel and completion arriving at the same time. A crash after a provider responds but before Postgres commits can cause a second provider invocation on resume. Preserve completed attempts and require manual resume so the user controls possible duplicate quota usage.

## 7. Delivery plan

| Milestone | Work | Exit criteria |
| --- | --- | --- |
| 0 — CLI verification | Test each installed CLI with a short prompt, inspect output and exercise timeout/cancellation | Record working command, version, auth mode and output format for each provider |
| 1 — Runner | Load YAML, validate references, execute with fake adapters, persist attempts in Postgres | Automated tests cover handoff, failure, retry, cancel and restart recovery |
| 2 — Local app | Implement real adapters and localhost UI | Run the same workflow from the UI, inspect step output and retry a failed step without rerunning earlier successful steps |
| 3 — First real workflow | Add the boxing lesson template, Markdown export and macOS setup instructions | On the target Mac, run brief → outline → script → scene prompts and verify the exported file |

## 8. Decisions for review

| Decision | Proposed starting point |
| --- | --- |
| Platform | macOS first, single user |
| Interface | Local browser UI, packaged with the Go runner |
| Workflow authoring | YAML files, with workflow selection and run controls in the UI |
| Concurrency | One active run with sequential steps |
| Retry | Manual retry from the failed or interrupted step |
| Google Flow | Manual handoff using exported scene prompts |
