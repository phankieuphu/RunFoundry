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

# 3. Start the background service: live mode (your signed-in CLI sessions) with
#    full access (agents edit files and run commands without a sandbox)
./bin/runfoundry                      # same as: runfoundry start, or runfoundry -live -full-access
./bin/runfoundry status               # URL, PID, mode and access
./bin/runfoundry logs --follow        # redacted service log; Ctrl+C stops following only
./bin/runfoundry stop

# Read-only agents, or demo mode with sample responses
./bin/runfoundry restart --no-full-access
./bin/runfoundry restart -live=false

# Attached to the terminal instead (Ctrl+C stops it)
./bin/runfoundry start --foreground
```

The service keeps its state (lock, `service.json`, control socket, logs) in a private
directory: `~/Library/Application Support/RunFoundry` on macOS, `$XDG_STATE_HOME/runfoundry`
(or `~/.local/state/runfoundry`) on Linux, or `$RUNFOUNDRY_STATE_DIR`. Only one service runs
per directory. It does not start again after a reboot; run `runfoundry` again.

## Security & Network Configuration
By default, RunFoundry binds strictly to `127.0.0.1:7340`.

To expose RunFoundry on a private LAN or Tailscale interface, **always set an auth token**.
With full access (the default) RunFoundry refuses to start on a non-loopback address without one:
```bash
export RUNFOUNDRY_AUTH_TOKEN="$(openssl rand -hex 32)"
./bin/runfoundry start -bind 0.0.0.0 -port 7340
```

## Environment Variables
| Variable | Purpose |
|---|---|
| `RUNFOUNDRY_DATABASE_URL` | Primary PostgreSQL connection URL |
| `DATABASE_URL` | Legacy alias for PostgreSQL connection URL |
| `RUNFOUNDRY_AUTH_TOKEN` | Bearer token required for all `/api/*` requests |
| `RUNFOUNDRY_LIVE` | `true`/`false`: live or demo providers when no `-live` flag is given |
| `RUNFOUNDRY_FULL_ACCESS` | `true`/`false`: full access when no `-full-access`/`--no-full-access` flag is given |
| `RUNFOUNDRY_STATE_DIR` | Service state directory (one service per directory) |
| `JIRA_URL`, `JIRA_EMAIL`, `JIRA_API_TOKEN` | Optional Jira Cloud integration credentials |
