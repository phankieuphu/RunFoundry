# RunFoundry HTTP & SSE API Reference

All API routes are served under `/api` with `Cache-Control: no-store`.

## Authentication
When `-auth-token` or `RUNFOUNDRY_AUTH_TOKEN` is set, every `/api/*` request must include either:
- `Authorization: Bearer <token>`
- `X-RunFoundry-Token: <token>`

Unauthenticated requests receive `401 Unauthorized`.

## Platform & Status Endpoints
| Method | Path | Description |
|---|---|---|
| `GET` | `/api/info` | Runtime mode (`live`) and available chat providers |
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

## Chats & Workspace Helpers
| Method | Path | Description |
|---|---|---|
| `GET` | `/api/chats` | List recent conversations |
| `POST` | `/api/chats` | Start a chat with a provider |
| `GET` | `/api/chats/{id}` | Get chat transcript |
| `GET` | `/api/chats/{id}/events` | SSE stream for live reply updates |
| `POST` | `/api/chats/{id}/messages` | Send a follow-up message |
| `POST` | `/api/chats/{id}/cancel` | Stop an in-flight reply |
| `GET` | `/api/folders` | Browse local filesystem folders for workspace selection |
| `GET` | `/api/github/account`, `/owners`, `/repos`, `/pulls` | GitHub CLI integration helpers |
| `GET` | `/api/jira/account`, `/projects` | Jira Cloud integration helpers |
