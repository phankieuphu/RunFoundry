---
name: runfoundry-runs
description: Inspect, debug, retry, continue or finish a RunFoundry workflow run (a run ID or a http://127.0.0.1:7340/runs/<id> link). Use when a step failed, a run is stuck, the user asks why a step failed or why it cannot be retried, or asks to complete a run. Never restarts work from scratch.
---

# Operating RunFoundry runs

The server (`make run-live`) listens on `http://127.0.0.1:7340`. Use `scripts/rf` for every run
operation. It calls the same HTTP API as the UI. `<run>` can be a full ID, a unique prefix, or `last`.

```bash
scripts/rf list                    # recent runs
scripts/rf status <run>            # every step: state, provider, duration, attempts, error; folder, stale, continuable, blocked
scripts/rf logs <run> <step>       # logs of the step's latest attempt (session ID, working directory, retries)
scripts/rf output <run> <step>     # what the step answered
scripts/rf watch <run> [seconds]   # print changes until the run stops (run it in the background)
scripts/rf continue <run> [step]   # resume a stopped step's CLI session, then the rest
scripts/rf retry <run> [step]      # Retry step: that step from scratch + what needs it (no step: every unfinished step)
scripts/rf pause <run> / resume <run>   # stop now, pick up later (cancel is final)
scripts/rf cancel <run>
scripts/rf providers               # are claude / codex / agy installed and signed in
scripts/probe-provider.sh claude|codex|antigravity   # tiny prompt through the CLI; prints what the CLI itself reports
```

## The user's hard rule: never lose work, never wait twice

- Agent work lives in the **run folder** `~/ai-workflow-runner/runs/<run-id>`, a clone of the run's
  GitHub repository. It is kept forever. Before any action, check what is already there:
  `git -C <folder> log --oneline | head` and `git -C <folder> status`.
- To finish a stopped run, use **Continue** first. It resumes the step's own CLI session
  (`claude --resume`, `codex exec resume`, `agy --conversation`), so the agent keeps everything it
  did. Use **Retry step** only when the session itself went wrong. Never start a new run to redo
  work that a stopped run already has.
- `stale` steps succeeded on work that has since run again. Continue and Retry run them again.
  That is expected, not a bug.

## Diagnosing a failed step

1. Run `scripts/rf status <run>` and `scripts/rf logs <run> <step>`.
2. Read the error:
   - `context deadline exceeded`: the step hit its `timeout`. The work is in the run folder and the
     session. Use Continue (it resumes the session). Consider a longer timeout in the workflow.
   - `…STATUS: BLOCKED|FAILED` in the reply: the agent reported that it is stuck (the first 20
     lines are checked). Read `scripts/rf output`, fix the cause (missing repo, branch, label,
     credentials), then Continue or Retry step.
   - `agy: did not return a successful result (status …: …)`: Antigravity's own error. If the reason
     is unclear, run `scripts/probe-provider.sh antigravity`. A one-off failure is usually a quota
     or network problem: retry the step.
   - `… unavailable, run -check-providers`: a CLI is not signed in. Ask the user to sign in.
3. Check what the agent left: the run folder's git log and status, and its branch.

## Why "Retry" is not offered

- Retry step needs the step's own prerequisites to have succeeded.
- While the run is **running** (parallel steps are still going), only a **failed** step can be
  retried. It joins the running steps. A step waiting for its automatic retry cannot be retried by
  hand. Older server builds only allow retries after the whole run stopped. If the server has not
  been restarted since that change, wait for the run to stop.
- Run workflow (`uses:`) steps are retried through their inner `<step>/<child>` steps.

## Server restarts

- Restarting the server interrupts running steps. Their sessions are kept, so Continue resumes
  them. Tell the user this before asking them to restart.
- Do not kill the user's server process yourself. Ask the user to restart it (`make run-live`),
  then verify with `lsof -iTCP:7340 -sTCP:LISTEN` and the process start time.
- After a Go change, the server must be restarted to pick it up. After a web change, run
  `make web-build` first: the UI is embedded at build time.
