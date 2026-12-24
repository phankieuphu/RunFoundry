# RunFoundry HTTP & SSE API Reference

All API routes are served under `/api` with `Cache-Control: no-store`.

## Authentication
When `-auth-token` or `RUNFOUNDRY_AUTH_TOKEN` is set, every `/api/*` request must include either:
- `Authorization: Bearer <token>`
- `X-RunFoundry-Token: <token>`

Unauthenticated requests receive `401 Unauthorized`.

### Principal
Model preferences and supervision requests act for a *principal*. Without an auth token the installation has one user, `local`. With a token, every holder of that shared token is the same principal (`token:<hash>`, derived from the token but never containing it): a shared token does not tell people apart, so per-user preference isolation needs per-user authentication, which is not built yet. Browser-initiated mutations from another origin are refused (`403`).

## Platform & Status Endpoints
| Method | Path | Description |
|---|---|---|
| `GET` | `/api/info` | Runtime mode (`live`), `fullAccess` (provider CLIs run without sandbox or permission checks) and available chat providers |
| `GET` | `/api/providers` | Full provider catalog with live CLI availability, version, capabilities, and default concurrency limits |
| `GET` | `/api/integrations` | Connection status for GitHub CLI, Jira Cloud, and planned triggers |
| `GET` | `/api/artifacts` | Generated downloadable Markdown artifacts from completed runs |

## Workflows
| Method | Path | Description |
|---|---|---|
| `GET` | `/api/workflows` | List all workflows sorted by ID |
| `POST` | `/api/workflows` | Create a workflow from YAML |
| `POST` | `/api/workflows/draft` | Generate or refine a workflow YAML draft using an AI provider |
| `GET` | `/api/workflows/{id}` | Get workflow summary |
| `GET` | `/api/workflows/{id}/definition` | Get editable YAML + parsed steps |
| `PUT` | `/api/workflows/{id}/definition` | Update workflow YAML |
| `DELETE` | `/api/workflows/{id}` | Delete a user-created workflow |
| `GET` | `/api/workflows/{id}/estimates` | Historical step duration estimates |

## Runs & Live Events
| Method | Path | Description |
|---|---|---|
| `GET` | `/api/runs` | List all runs (newest first) |
| `POST` | `/api/runs` | Start a new run (`workflow`, `inputs`, optional `workspace`, `githubRepo`, `pullRequests`, `jiraProject`, `jiraIssues`) |
| `GET` | `/api/runs/{id}` | Get full run detail, steps, attempts, timestamps, and step logs |
| `GET` | `/api/runs/{id}/events` | Server-Sent Events (SSE) stream of live run updates |
| `POST` | `/api/runs/{id}/cancel` | Cancel an active run |
| `POST` | `/api/runs/{id}/retry` | Retry failed or interrupted steps |
| `POST` | `/api/runs/{id}/continue` | Resume a step from its partial output |
| `GET` | `/api/runs/{id}/export` | Download combined Markdown report (`<workflow>.md`) |

## Models & Preferences
The full contract is in [openapi.yaml](openapi.yaml).

| Method | Path | Description |
|---|---|---|
| `GET` | `/api/models` | `{models: [{id, name, provider, available, isDefault, capabilities, unavailableReason?}]}`. IDs such as `claude:opus` are opaque; the provider's own model name never leaves the server |
| `GET` | `/api/preferences/model` | `{modelId, updatedAt}`, both `null` when nothing is saved |
| `PUT` | `/api/preferences/model` | `{modelId}` → `200 {modelId, updatedAt}`; `422 INVALID_MODEL` / `MODEL_UNAVAILABLE` / `MODEL_INCOMPATIBLE`. `{modelId: null}` clears it |
| `DELETE` | `/api/preferences/model` | "Use workflow defaults": clears the saved model → `200 {modelId: null, updatedAt: null}` |

**Who you are.** Preferences belong to a principal, and supervising a run needs one. Without `-auth-token` the principal is the local OS user's browser after it signed in with a `runfoundry open` link (`GET /auth/local?code=` sets an HttpOnly, SameSite=Strict cookie); any other request has no principal and gets `401 UNAUTHORIZED` from these endpoints, while `GET /api/info` reports `signedIn: false`. With `-auth-token`, everyone holding the token is one principal. Runs have no owner, so every authenticated principal may supervise every run (`services.AuthenticatedRunManagers`); supervision status is readable without signing in. Without a principal, `POST /api/runs` uses no saved preference.

`POST /api/runs` accepts an optional `modelId`. Which model a step runs with:

1. the step's own `model` in the workflow;
2. `modelId` from the request (`422 MODEL_INCOMPATIBLE` when it fits no step);
3. the principal's saved preference (silently not used when it fits no step; an error when it became unavailable — it is never replaced by another model; choose another model or "Use workflow defaults");
4. the provider CLI's default.

A model applies only to steps of its provider. The run records `selectedModelId` and `effectiveModels` (step ID → model ID, `<provider>:default` for the CLI default) when it starts; later preference changes affect only new runs.

## Supervision
| Method | Path | Description |
|---|---|---|
| `POST` | `/api/runs/{id}/supervise` | Body `{}` or empty. `202` with a new session; `200` with the same session for a repeated request. `404 RUN_NOT_FOUND`, `409 RUN_NOT_ELIGIBLE`, `503 PROVIDER_UNAVAILABLE` |
| `GET` | `/api/runs/{id}/supervision` | The run's supervision; `inactive` with `eligible` and `reason` when it has no session |
| `POST` | `/api/runs/{id}/supervision/retry` | `{expectedRevision}` → `202`. Only a `failed` session; `409 STALE_REVISION` when the revision moved on |

Supervision object: `{runId, sessionId, status, eligible, reason, revision, updatedAt, errorCode?}`.

- **Eligible runs** are running, failed, interrupted or paused, with at least one unfinished agent step, and the supervisor's provider (Claude unless the workflow's supervisor names another) is configured. Completed and canceled runs are not.
- **What activation does:** a running run adopts the supervisor at once, and it decides about agent steps that already failed; a failed or interrupted run executes again, but only after the supervisor decides about each stopped agent step (nothing else is rerun unless it needs one of them); a paused run keeps the supervisor for when it resumes. The supervisor's existing safeguards (no force pushes, admin merges, skipped checks or deleted protected branches) still apply, with or without full access.
- **Status** follows the run: `starting` while the engine adopts it, `active` while the run executes, `waiting_for_user` once it stops without succeeding (retry, continue or answer the supervisor's question), `completed` when it succeeds or is canceled. `failed` means activation could not start; `errorCode` says why (`ENGINE_BUSY` when another run is executing, `PROVIDER_UNAVAILABLE`, `ENGINE_REJECTED`, `INTERRUPTED` when the app stopped mid-activation or the activation was abandoned). A session never stays `starting`: once its request is canceled or a database write fails, the next status read or activation settles it (to the run's status when the supervisor did turn on, else `failed` with `INTERRUPTED`, which Retry accepts), without restarting the app. A session another process is starting is given 2 minutes.
- **Reasons:** `ALREADY_REQUESTED`, `ALREADY_ACTIVE`, `WAITING_FOR_USER`, `SUPERVISION_COMPLETED`, `ACTIVATION_FAILED`, `SUPERVISED_BY_CONFIGURATION` (the workflow or run start turned it on; no session), `RUN_FINISHED`, `NO_SUPERVISABLE_STEPS`, `PROVIDER_UNAVAILABLE`.
- **Duplicates:** one session per run is enforced by the database (`run_supervisions.run_id` primary key) and activation is serialized per run in the process, so concurrent requests from any number of clients get the same `sessionId` and start one supervisor.
- **Live updates:** `GET /api/runs/{id}/events` snapshots carry `supervision`; after each snapshot whose supervision changed a `supervision.updated` event carries the supervision object. Ignore events with a lower `revision` than you have, and refetch after reconnecting.

## Error codes
The endpoints above answer errors as `{"error": "<message>", "code": "<CODE>"}`. Other endpoints still answer `{"error"}` only.

| Status | Code | Meaning |
|---|---|---|
| 400 | `INVALID_REQUEST` | Malformed request |
| 401 | `UNAUTHORIZED` | Authentication required |
| 403 | `FORBIDDEN` | Insufficient privileges |
| 404 | `RUN_NOT_FOUND` | Run does not exist or is inaccessible |
| 404 | `CHAT_NOT_FOUND` | Chat does not exist (`/api/chats/{id}/run`) |
| 409 | `RUN_NOT_ELIGIBLE` | Invalid supervision state |
| 409 | `STALE_REVISION` | Concurrent state change |
| 422 | `INVALID_MODEL` | Unknown model |
| 422 | `MODEL_UNAVAILABLE` | Model cannot currently be used |
| 422 | `MODEL_INCOMPATIBLE` | Workflow and model are incompatible |
| 503 | `PROVIDER_UNAVAILABLE` | Provider dependency is unavailable |
| 500 | `INTERNAL_ERROR` | Unexpected server failure (details are only logged) |

## Chats & Workspace Helpers
| Method | Path | Description |
|---|---|---|
| `GET` | `/api/chats` | List recent conversations |
| `POST` | `/api/chats` | Start a chat with a provider |
| `GET` | `/api/chats/{id}` | Get chat transcript |
| `GET` | `/api/chats/{id}/events` | SSE stream for live reply updates |
| `POST` | `/api/chats/{id}/messages` | Send a follow-up message |
| `POST` | `/api/chats/{id}/cancel` | Stop an in-flight reply |
| `PUT` | `/api/chats/{id}/run` | Link the chat to a run: `{runId}` (`null` unlinks) → `200` chat with `runId`. The chat page then shows the run and **Supervise Run** |
| `DELETE` | `/api/chats/{id}/run` | Unlink the chat's run → `200` chat |
| `GET` | `/api/folders` | Browse local filesystem folders for workspace selection |
| `GET` | `/api/github/account`, `/owners`, `/repos`, `/pulls` | GitHub CLI integration helpers |
| `GET` | `/api/jira/account`, `/projects` | Jira Cloud integration helpers |
