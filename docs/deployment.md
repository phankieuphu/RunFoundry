# Installation & Self-Hosted Deployment Guide

## Prerequisites
- Go 1.24+
- Node.js 22+
- PostgreSQL 15+
- Optional (for `-live` mode): signed-in `codex`, `claude`, `antigravity`, and/or `gh` CLIs.

## Quickstart (Local)
```bash
# 1. Create the local PostgreSQL database
make db-create

# 2. Build the embedded frontend + single Go binary (./bin/runfoundry)
make build

# 3. Run in demo mode (sample responses, localhost only)
./bin/runfoundry

# 4. Run in live mode (uses your local signed-in CLI sessions)
./bin/runfoundry -live
```

## Security & Network Configuration
By default, RunFoundry binds strictly to `127.0.0.1:7340`.

To expose RunFoundry on a private LAN or Tailscale interface, **always set an auth token**:
```bash
export RUNFOUNDRY_AUTH_TOKEN="$(openssl rand -hex 32)"
./bin/runfoundry -live -bind 0.0.0.0 -port 7340
```

## Environment Variables
| Variable | Purpose |
|---|---|
| `RUNFOUNDRY_DATABASE_URL` | Primary PostgreSQL connection URL |
| `DATABASE_URL` | Legacy alias for PostgreSQL connection URL |
| `RUNFOUNDRY_AUTH_TOKEN` | Bearer token required for all `/api/*` requests |
| `JIRA_URL`, `JIRA_EMAIL`, `JIRA_API_TOKEN` | Optional Jira Cloud integration credentials |
