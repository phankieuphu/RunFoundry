---
name: runfoundry-workflow
description: Write or change a RunFoundry workflow YAML (steps, providers, parallel needs, model/effort/retries, GitHub and Jira steps, Run workflow steps). Use when the user wants a new workflow, wants to edit one, or asks why a workflow is refused on save or start.
---

# Writing RunFoundry workflows

The full reference is `README.md` → "Configuring a workflow". The bundled examples are in
`workflows/*.yaml`; `architecture-debate.yaml` shows parallel rounds.

## Where the file goes

- Bundled (read-only, embedded): `workflows/<id>.yaml`. Loaded from disk with `make run-dev`.
- The user's own and edited workflows:
  `~/Library/Application Support/ai-workflow-runner/workflow-edits/<id>.yaml`. A file here
  overrides a bundled workflow with the same ID. Edit this file when changing a workflow the user
  runs. Do not change a bundled one unless they ask.
- Or save it through the API: `PUT /api/workflows/{id}/definition`. It validates exactly like a
  run start and returns the reason when it refuses.

## Shape

```yaml
version: 1
id: feature-loop             # kebab-case, unique
retries: 2                   # optional default for every step (0-5)
on_warning: fail             # STEP_STATUS: WARNING fails the step (default) | pass
supervisor:                  # optional settings; the supervisor is on by default
  effort: low                #   (Claude decides about failed/warning agent steps)
steps:
  - id: plan
    provider: claude         # claude | codex | antigravity | github | jira   (or uses: <workflow-id>)
    model: claude-opus-5-5   # optional; the CLI's default when omitted
    effort: high             # none minimal low medium high xhigh max
    timeout: 20m             # default 2m (the server's -timeout); give long coding steps 30m-60m
    retries: 3               # overrides the workflow; 0 = never retry
    needs: []                # [] = start at once; omitted = after the previous step
    skills: [go-conventions] # Library skills it follows (agent steps only)
    scripts: [run-tests]     # Library scripts it may run (full access only)
    profile: work            # provider profile (account) to run as; Providers page
    github_account: my-bot   # gh login for this step (agent or github steps)
    on_warning: pass         # this step may finish with a warning
    prompt: |
      Plan: {{ input.brief }}
  - id: retry-build
    provider: claude
    check: make test         # runs first: exit 0 = step done, AI not called
    prompt: |
      Fix what still fails.
  - id: build
    provider: codex
    needs: [plan]
    prompt: |
      {{ steps.plan.output }}
```

## Rules the validator enforces

- `needs` may name only steps listed earlier, so there are no cycles.
- `{{ steps.<id>.output }}` may only name a step this step needs, directly or through other
  steps.
- `model` and `effort` are allowed on agent steps only. `retries` must be between 0 and 5.
- GitHub actions: `read_pull_request`, `create_issue`, `create_pull_request` (the branch must
  already be pushed), `close_issue`, `close_pull_request`. There is no merge or delete action.
- Jira actions: `read_issue`, `create_issue`, `add_comment`.
- `skills` and `scripts` must exist in the Library (`GET /api/skills`, `GET /api/scripts`;
  files in `~/Library/Application Support/runfoundry/library/`) and are allowed on agent steps only.
- `uses:` takes only `with: {brief: …}`. Nesting is limited to 8 levels.
- `check`, `profile` and `on_warning` are for agent steps only; `github_account` for agent and
  GitHub steps. `on_warning` is `fail` or `pass`.
- `supervisor` fields are all optional: `provider` (default claude), `profile`, `model`, `effort`,
  `max_interventions` (at most 5, default 2).
  A `profile` must exist for the step's provider when the run starts.

## Prompts that survive failures

- Agents run in the run folder: a clone of the run's GitHub repo when one is chosen. Tell coding
  steps to commit on a feature branch and never touch `main`, `master` or `develop` directly.
- The engine asks every agent to end its reply with `STEP_STATUS: DONE | WARNING | FAILED - why`.
  `FAILED` fails the step; `WARNING` (work left undone, such as a merge a ruleset blocked) fails it
  too unless `on_warning: pass`, and is not retried automatically. Do not ask for a conflicting
  final line. Without a `STEP_STATUS` line, any other `…STATUS:` line ending in `BLOCKED`, `FAILED`,
  `ERROR`, `INCOMPLETE` or `NOT_…` (except `NOT_NEEDED`) fails the step.
- The supervisor is on by default: on a failed or warning agent step, Claude retries it with an
  instruction, accepts it, or stops and asks the user. It never bypasses branch protections. Users
  untick *Supervise this run* to turn it off; `supervisor:` in the workflow only sets its provider,
  profile, model, effort and `max_interventions`.
- Tell implementation steps to check the existing files and commits first, so a retry finishes the
  work instead of redoing it.
- For a "verify and retry" step, use `check: <build/test command>` instead of asking the agent to
  find out whether anything is wrong. The engine runs it in the run folder: when it passes, the
  step succeeds with `RETRY_STATUS: NOT_NEEDED` and no CLI call; when it fails, its output is added
  to the prompt, and the check runs again after the agent (still failing fails the step).
- Pick each provider for what it is good at: `claude` for code and repo work, `codex` for
  planning and review, `antigravity` for UI. Keep fast steps on low effort.
- Steps with `needs: []` or the same prerequisites run in parallel (up to `-max-parallel`, default
  4). Parallel coding steps share one folder, so give them separate directories or branches.

## Check it

- Save it through the UI or the API to see validation errors. Start a demo run with
  `make run-dev` (demo provider, no cost) to check the order of steps and the parallel layout.
