# Native service management for RunFoundry

PR #21 landed on master at 21495fa. Build this follow-up on ai/next-feature and submit a PR to master.

## Decision and scope

Choose the first P1 item, native systemd and launchd integration. A detached process survives terminal closure, but a crash still requires intervention. OS supervision benefits existing local installations and reuses the instance lock, readiness probe and graceful shutdown. It has fewer identity dependencies than role-based administration. No usage data distinguishes the P1 items, so backlog order breaks the tie.

Ship opt-in, single-user management on Linux and macOS. Recover from abnormal exits and optionally start at login. Linux user units can start at boot where an administrator has already enabled lingering. A macOS LaunchAgent starts in a login session. Defer pre-login system services, changes to lingering, root installation, Windows, multiple profiles and automatic replay of interrupted work.

## Shared contract and CLI experience

The CLI is the management API. Preserve the existing HTTP, OpenAPI, TypeScript, SSE and private socket contracts. No web lifecycle endpoints or Vue changes. Keep the existing runtime access banner and browser sign-in flow. Document the following commands in config help, README and docs/deployment.md.

| Command | Result |
| --- | --- |
| runfoundry service install [--at-login] [--no-full-access or --full-access] | Validate and register a user job, start now, wait for readiness. Login startup defaults off on first install. |
| runfoundry service enable / disable | Change future login startup while preserving current running or stopped state. |
| runfoundry service status | Show manager, registration, login setting, observed job state, application health, actual access and safe failure advice. |
| runfoundry service uninstall | Stop, verify lock release and remove only owned registration and management metadata. Preserve configuration, secrets, logs and application data. |
| runfoundry, start, stop, restart | Delegate to the registered manager when installed. Stop suppresses recovery until explicit start or the next enabled login. |
| status, logs, logs --follow, open | Retain existing behavior. Include manager ownership in status. Only interactive open prints a managed sign-in link. |

Repeated identical operations succeed without duplicate jobs. Reinstall with changed settings is an explicit update. Preserve prior login and access choices when omitted. Reject conflicting flags, runtime changes on managed start/restart and a competing foreground start with actionable guidance before disruption. Leave diagnostics and one-shot commands untouched. Preserve existing exit conventions for existing commands. New mutations return zero only after verification. Status reports absent, stopped, starting, running, stopping, unhealthy or unknown and returns zero only for a verified healthy instance. Test help and output as public interfaces.

## Backend and implementation order

1. Extend config parsing and internal/adapters/service/manager.go. Define a small Go adapter for inspect, register/update, set login policy, start, stop and unregister. Inject a context-bound command runner. Use platform build tags, absolute executable paths, argument arrays and bounded sanitized errors. Unsupported systems and unavailable user managers fail with setup instructions. Never silently fall back to a second launcher.
2. Add an internal managed entry point that calls runInstance directly in the foreground. Avoid the detach path and Foreground's sign-in output. Reuse rotating redacted logs, signal handling, metadata and the private control socket. Suppress raw stdout/stderr in OS logs. The worker takes only the instance lock. CLI mutations take the lifecycle lock around inspection, configuration, manager calls and verification. This avoids deadlock while the parent waits. Recheck manager identity and socket instance metadata before declaring success. Job submission alone is insufficient.
3. Reuse ServiceSettings and ApplySettings validation. Pin absolute binary, working directory, workflow and provider paths, and resolve PATH explicitly for noninteractive launches. Validate executable availability and required dependencies before changing a live job. Preserve restricted and demo modes. Require explicit full-access consent for first unattended full-access use, otherwise default new managed installations to restricted. Show effective mode and any change before activation. Reject unreadable settings, missing required auth or changed database fingerprint before stopping. Never infer missing secrets from an interactive shell at login.
4. Use a user-provisioned owner-only JSON file in the private state directory for required auth token and database URL. Document its schema and precedence for managed execution. Read directly in the worker and preflight using the same loader. Reject symlinks, incorrect ownership or broad permissions. Never copy ambient secrets into files, arguments, unit definitions, metadata or output. Validate other enabled integrations and reject configurations that cannot be reproduced safely. Keep open aware of managed auth requirements.
5. Linux uses a systemd user unit under the user configuration directory, daemon-reload, explicit start/stop and enable/disable for default.target. Use Restart=on-failure, restart delay and start-rate limits. macOS uses a per-user LaunchAgent in the GUI domain with ProgramArguments, KeepAlive on unsuccessful exit and ThrottleInterval. Use a private job definition outside LaunchAgents for manual-only registration. Use bootstrap, bootout and kickstart with the same label. Account for implicit startup with KeepAlive when switching login policy. Stage the next-login definition separately from the loaded job and verify no duplicate label or unwanted start. Test actual logout/login behavior.
6. Bound retries on both platforms. Record consecutive short-lived failures in private state, reset after sustained health or explicit repair/start, and exit cleanly after the threshold to suppress launchd retries. Expose the reason through status. Use manager stop to prevent respawn, allow the application's shutdown budget and verify lock release. Never signal a stored PID. A hung but live process is reported unhealthy and requires explicit intervention.
7. Refuse takeover of a running standalone instance and explain how to stop it. Verify ownership of existing files and loaded jobs. Stage changes with atomic renames and a recoverable operation marker. On failure restore prior owned files, registration and running state where safe. If rollback fails, report partial state, block competing starts and provide a repair command via repeated install or uninstall. Never overwrite foreign definitions. Verify removal before restoring detached defaults.

## Persistence and compatibility

No PostgreSQL migration, repository changes or new run fields. Keep manager type, label, definition path, login preference, non-secret settings and schema version in owner-only local metadata. Use 0700 directories and 0600 files. Manager inspection determines registration, the OS lock determines instance ownership and the socket confirms health. Treat disagreement as unknown until reconciled. Reuse existing startup recovery for runs and supervision. Verify a crash cannot dispatch an already processed attempt again. Uninstall before a binary downgrade and verify restricted standalone startup with original credentials.

## Verification and release gates

- Unit tests cover parsing, configuration precedence, escaping paths with spaces and special characters, permissions, secret canaries, invalid metadata, unsupported managers, timeouts and rollback at each mutation boundary. Validate generated units with systemd-analyze verify and plists with plutil -lint.
- Run go test -race -count=1 ./..., go vet ./... and existing disposable PostgreSQL recovery tests. Exercise real binaries with isolated state and controlled providers. Race install/start/restart/stop and assert one lock holder, one listener and one registered job.
- On a Linux user manager and a macOS GUI test account verify install twice, crash and recovery with a new instance ID, repeated failure cutoff, manual stop without respawn, login enabled and disabled across real sessions, policy changes while stopped, and uninstall twice. Verify Linux boot separately with lingering already enabled. Record manual evidence where CI lacks sessions.
- Exercise occupied ports, unavailable database, removed binary, missing token, altered database, interrupted update and shutdown during a supervised attempt. Assert no access escalation, duplicate execution or secret leakage in manager output, logs or files. Confirm normal shutdown and restart preserve restricted settings.
- Run a terminal test for detached startup after uninstall and a browser smoke test for open, authentication, runtime banner and reconnect after recovery. Keep general OpenAPI/type drift automation as separate backlog work.
- Release only after both native platform matrices pass, existing standalone behavior passes, deployment and rollback instructions are tested, and the PR receives review with test evidence. Roll out opt-in only.

## Estimate and main risks

Allow 7–10 engineering days for one engineer. Spend 2 on contracts and worker safety, 2–3 on adapters, 1–2 on reconciliation and 2–3 on platform verification and documentation. Start with a macOS login-policy prototype because launchd registration and automatic launch are coupled. Access to real login sessions is the main scheduling dependency. Treat duplicate ownership, unexpected full access, secret disclosure and restart loops as release blockers.
