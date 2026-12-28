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
per directory. A standalone service does not start again after a reboot; run `runfoundry` again,
or install it natively.

## Native service (systemd user unit / macOS LaunchAgent)

```bash
# Credentials of the managed service (never read from the environment)
cat > "$STATE_DIR/managed-secrets.json" <<'JSON'
{"schemaVersion": 1, "databaseUrl": "postgres://localhost:5432/runfoundry?sslmode=disable"}
JSON
chmod 600 "$STATE_DIR/managed-secrets.json"

./bin/runfoundry service install --at-login     # restricted access unless --full-access is given
./bin/runfoundry service status
```

`$STATE_DIR` is the state directory above. Install from a desktop or login session of the user
(no root needed). The service restarts after a crash, at most 5 times in a row before it stops
recovering (`runfoundry start` resumes it); `runfoundry stop` keeps it stopped. Change settings with
`runfoundry service install <flags>`, which verifies the new instance and restores the previous one
if it fails.

**Rollback / downgrade:** run `runfoundry service uninstall` before installing an older binary.
It stops the service and removes only the unit or plist RunFoundry wrote, `native-service.json` and
`recovery.json`; settings, `managed-secrets.json`, logs and the database stay, and `runfoundry start`
runs it standalone again (pass `-auth-token`/`-db` again if the service used them).

## Updating
```bash
runfoundry update --check     # check the latest GitHub Release without installing
runfoundry update             # update via Homebrew or GitHub Releases (SHA-256 verified) and restart
runfoundry update --no-restart
runfoundry update --version v1.2.0   # direct binary installs only
```

- **Homebrew installs** run `brew update` and `brew upgrade phankieuphu/tap/runfoundry`. If a native
  service is registered and Homebrew moved the binary to a new Cellar path, `update` refreshes the
  registration via `service install` (keeping existing login, access, and `managed-secrets.json`
  settings).
- **Direct binary installs** download the matching release archive and `checksums.txt`, verify the
  SHA-256 digest before extracting, atomically replace the executable, and restart the running
  service using the new binary. If a standalone service requires `-auth-token` or a non-default
  `-db` that is not set in the environment, `update` leaves it running and prints the `restart`
  command to run manually.
- Development builds (`Version = "dev"`) are never overwritten unless `--force` is passed.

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
