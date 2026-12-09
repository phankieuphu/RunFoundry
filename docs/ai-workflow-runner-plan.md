# AI Workflow Runner — Implementation Plan

**Status:** Draft for review · 9 December 2026  
**Repository:** `ai-workflow-runner` · **Target:** Single-user macOS app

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
| Persistence | SQLite stores workflow snapshots, step attempts, final outputs and errors |
| Final deliverable | One Markdown export with the outline, script and scene prompts |

Later candidates include scheduling, parallel branches, a visual editor and a separate Google Flow video-generation integration. The first release ends at scene prompts.

## 3. Architecture

~~~mermaid
flowchart TD
    UI["Local web UI"] --> R["Go workflow runner"]
    Y["YAML workflow"] --> R
    R --> DB["SQLite run history"]
    R --> A["Provider adapters"]
    A --> C["Codex CLI"]
    A --> CL["Claude Code CLI"]
    A --> G["Antigravity CLI"]
~~~

Use one Go binary with `net/http`, embedded HTML templates and small amounts of JavaScript. Poll run status in the first release. Keep parsing, execution and provider-specific output handling in separate packages. Use a pure-Go SQLite driver if it passes the macOS packaging check.

Each adapter resolves its binary, checks installed version and available login status, invokes a fixed argument list, and returns final text, exit status and a concise error. Use stdin where the provider supports it. Validate workflow fields before starting. Treat outputs as data passed to the next prompt, never as shell arguments to interpret or execute. Run each text-generation step from a dedicated working directory with provider-supported tool restrictions. Keep credentials managed by the official CLIs.

The HTTP server binds to loopback. Protect run-changing requests against cross-origin browser calls. Bound prompt and output sizes and omit raw provider traces from run history by default.

## 4. Provider verification

| Step | CLI entry point to test | What to verify |
| --- | --- | --- |
| Outline | `codex exec` | ChatGPT sign-in is reused and final text can be captured independently of event logs |
| Script | `claude -p` | Personal Claude Code sign-in works for unattended local use under the applicable plan and terms |
| Scene prompts | `agy -p` | Google sign-in is reused and print mode returns the final answer in the expected format |

These are proposed integrations. The plan does not assume that the user's installed versions, sign-ins or allowances have been tested. If a provider fails the account or permission check, record the blocker and keep its adapter disabled until resolved. Use synthetic responses to continue testing the runner itself.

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

Store one row per run and one row per step attempt. Status updates must account for cancel and completion arriving at the same time. A crash after a provider responds but before SQLite commits can cause a second provider invocation on resume. Preserve completed attempts and require manual resume so the user controls possible duplicate quota usage.

## 7. Delivery plan

| Milestone | Work | Exit criteria |
| --- | --- | --- |
| 0 — CLI verification | Test each installed CLI with a short prompt, inspect output and exercise timeout/cancellation | Record working command, version, auth mode and output format for each provider |
| 1 — Runner | Load YAML, validate references, execute with fake adapters, persist attempts in SQLite | Automated tests cover handoff, failure, retry, cancel and restart recovery |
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
