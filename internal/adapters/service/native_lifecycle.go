//go:build unix

package service

import (
	"bytes"
	"context"
	"fmt"
	"os"
	"path/filepath"
	"runtime"
	"slices"
	"strings"
	"time"

	"runfoundry/config"
)

// workerArgs are the arguments the native manager runs the binary with.
var workerArgs = []string{config.CommandService, config.ServiceRun}

// native returns the adapter of this system's service manager.
func (m *Manager) native() (NativeAdapter, error) {
	if m.Native != nil {
		return m.Native, nil
	}
	adapter, err := defaultNative(m.Dir)
	if err != nil {
		return nil, err
	}
	m.Native = adapter
	return adapter, nil
}

// Service runs a runfoundry service action.
func (m *Manager) Service(ctx context.Context, cfg config.Config, run RunFunc) int {
	if cfg.ServiceAction == config.ServiceRun {
		return runWorker(m.Dir, run)
	}
	adapter, err := m.native()
	if err != nil {
		fmt.Fprintf(m.Err, "error: %v\n", err)
		return ExitFailed
	}
	if cfg.ServiceAction == config.ServiceStatus {
		return m.nativeStatus(ctx, adapter)
	}
	lock, ok := m.lifecycle(ctx)
	if !ok {
		return ExitFailed
	}
	defer lock.Unlock()
	switch cfg.ServiceAction {
	case config.ServiceInstall:
		return m.install(ctx, adapter, cfg)
	case config.ServiceUninstall:
		return m.uninstall(ctx, adapter, cfg.StopTimeout)
	case config.ServiceEnable, config.ServiceDisable:
		return m.setLogin(ctx, adapter, cfg.ServiceAction == config.ServiceEnable)
	}
	fmt.Fprintf(m.Err, "unsupported service action %q\n", cfg.ServiceAction)
	return ExitUsage
}

// managedPATH is the PATH the worker gets: the absolute entries of the
// installing user's PATH, then the system directories. It holds no secret.
func managedPATH() string {
	var dirs []string
	add := func(dir string) {
		if dir != "" && filepath.IsAbs(dir) && !slices.Contains(dirs, dir) {
			dirs = append(dirs, dir)
		}
	}
	for _, dir := range filepath.SplitList(os.Getenv("PATH")) {
		add(filepath.Clean(dir))
	}
	if runtime.GOOS == "darwin" {
		add("/opt/homebrew/bin")
	}
	for _, dir := range []string{"/usr/local/bin", "/usr/bin", "/bin", "/usr/sbin", "/sbin"} {
		add(dir)
	}
	return strings.Join(dirs, string(os.PathListSeparator))
}

// buildSpec pins absolute paths for a launch without a login shell.
func (m *Manager) buildSpec(atLogin bool) (NativeSpec, error) {
	exe := m.Executable
	if exe == "" {
		var err error
		if exe, err = os.Executable(); err != nil {
			return NativeSpec{}, fmt.Errorf("cannot locate the runfoundry binary: %w", err)
		}
	}
	exe, err := filepath.EvalSymlinks(exe)
	if err != nil {
		return NativeSpec{}, fmt.Errorf("cannot resolve the runfoundry binary: %w", err)
	}
	if exe, err = filepath.Abs(exe); err != nil {
		return NativeSpec{}, err
	}
	info, err := os.Stat(exe)
	if err != nil || !info.Mode().IsRegular() || info.Mode().Perm()&0o100 == 0 {
		return NativeSpec{}, fmt.Errorf("the runfoundry binary %s is not an executable file", exe)
	}
	home, err := os.UserHomeDir()
	if err != nil {
		return NativeSpec{}, err
	}
	stateDir, err := filepath.Abs(m.Dir)
	if err != nil {
		return NativeSpec{}, err
	}
	return NativeSpec{Executable: exe, Args: slices.Clone(workerArgs), WorkDir: home, StateDir: stateDir,
		Path: managedPATH(), AtLogin: atLogin}, nil
}

// serverSettingNames are the flags that change what a service runs with.
var serverSettingNames = []string{"bind", "port", "workflows", "max-parallel", "timeout", "live", "full-access", "auth-token", "db"}

// explicitServerSettings lists the settings given to start or restart.
func explicitServerSettings(cfg config.Config) []string {
	var given []string
	for _, name := range serverSettingNames {
		if cfg.Explicit(name) {
			given = append(given, name)
		}
	}
	return given
}

// install registers, starts and verifies the managed service, or updates an
// existing registration. The caller holds the lifecycle lock.
func (m *Manager) install(ctx context.Context, adapter NativeAdapter, cfg config.Config) int {
	if err := adapter.Available(ctx); err != nil {
		fmt.Fprintf(m.Err, "error: %v\nNothing was installed.\n", err)
		return ExitFailed
	}
	reg, err := loadRegistration(m.Dir)
	if err != nil {
		fmt.Fprintf(m.Err, "error: %v\nRun runfoundry service uninstall to remove the damaged registration, then install again.\n", err)
		return ExitFailed
	}
	if reg != nil && reg.Manager != adapter.Name() {
		fmt.Fprintf(m.Err, "error: RunFoundry is registered with %s, not %s; uninstall it there first.\n", reg.Manager, adapter.Name())
		return ExitFailed
	}
	if err := checkForeign(adapter.DefinitionPaths()); err != nil {
		fmt.Fprintf(m.Err, "error: %v\nNothing was installed.\n", err)
		return ExitFailed
	}
	secrets, err := loadManagedSecrets(m.Dir)
	if err != nil {
		fmt.Fprintf(m.Err, "error: %v\nNothing was changed.\n", err)
		return ExitUsage
	}
	if missing := unreproducibleEnv(secrets); len(missing) > 0 {
		fmt.Fprintf(m.Err, "error: %s is set in this shell, but the managed service never reads the environment.\n"+
			"Add it to %s (owner-only, mode 0600) or unset it, then install again. Nothing was changed.\n",
			strings.Join(missing, ", "), filepath.Join(m.Dir, secretsFile))
		return ExitUsage
	}
	first := reg == nil
	cfg.AuthToken, cfg.Database = secrets.AuthToken, secrets.DatabaseURL
	cfg.SignalURL, cfg.SignalAccount, cfg.SignalAttachmentsDir = secrets.SignalURL, secrets.SignalAccount, secrets.SignalAttachmentsDir
	if !m.applySettings(&cfg) {
		return ExitUsage
	}
	if first && !cfg.Explicit("full-access") {
		// Unattended full access needs explicit consent.
		cfg.FullAccess = false
	}
	if cfg.WorkflowsDir != "" {
		if cfg.WorkflowsDir, err = filepath.Abs(cfg.WorkflowsDir); err != nil {
			fmt.Fprintf(m.Err, "error: %v\n", err)
			return ExitUsage
		}
	}
	atLogin := reg != nil && reg.AtLogin
	if cfg.Explicit("at-login") {
		atLogin = cfg.AtLogin
	}
	settings := cfg.Settings()
	if err := checkManagedConfig(cfg, &settings, nil); err != nil {
		fmt.Fprintf(m.Err, "error: %v\nNothing was changed.\n", err)
		return ExitUsage
	}
	spec, err := m.buildSpec(atLogin)
	if err != nil {
		fmt.Fprintf(m.Err, "error: %v\nNothing was changed.\n", err)
		return ExitFailed
	}
	definition, err := adapter.Render(spec)
	if err != nil {
		fmt.Fprintf(m.Err, "error: %v\nNothing was changed.\n", err)
		return ExitFailed
	}
	state, err := adapter.Inspect(ctx)
	if err != nil {
		fmt.Fprintf(m.Err, "error: cannot inspect the %s registration: %v\nNothing was changed.\n", adapter.Name(), err)
		return ExitFailed
	}
	if held, err := isLocked(filepath.Join(m.Dir, lockFile)); err != nil {
		fmt.Fprintf(m.Err, "error: %v\n", err)
		return ExitFailed
	} else if held && !state.Active {
		fmt.Fprintln(m.Err, "error: a standalone RunFoundry instance is running for this user. RunFoundry will not take it over.\n"+
			"Stop it with runfoundry stop, then run runfoundry service install again. Nothing was changed.")
		return ExitFailed
	}

	previousSettings, _ := LoadSettings(m.Dir)
	current := readDefinition(adapter.DefinitionPath(atLogin))
	unchanged := reg != nil && state.Registered && state.AtLogin == atLogin && bytes.Equal(current, definition) &&
		previousSettings != nil && *previousSettings == settings && interruptedOperation(m.Dir) == nil
	if unchanged && state.Active {
		if probe, meta := m.probe(ctx); probe == StateRunning && meta != nil {
			fmt.Fprintf(m.Out, "RunFoundry is already installed with %s and running; nothing changed.\n\n", adapter.Name())
			return m.nativeStatus(ctx, adapter)
		}
	}

	m.describeInstall(adapter, reg, cfg, atLogin, previousSettings)
	snap := installSnapshot{reg: reg, settings: readSettingsRaw(m.Dir), wasActive: state.Active, wasRegistered: state.Registered}
	if reg != nil {
		snap.definition = readDefinition(reg.DefinitionPath)
	}
	if err := beginOperation(m.Dir, "install"); err != nil {
		fmt.Fprintf(m.Err, "error: %v\nNothing was changed.\n", err)
		return ExitFailed
	}
	previousID := ""
	if meta, _ := readMetadata(m.Dir); meta != nil {
		previousID = meta.InstanceID
	}
	fail := func(step string, err error) int {
		fmt.Fprintf(m.Err, "error: %s failed: %v\n", step, err)
		return m.rollbackInstall(ctx, adapter, snap, cfg)
	}
	if state.Active {
		if err := m.nativeStop(ctx, adapter, cfg.StopTimeout); err != nil {
			return fail("stopping the running service", err)
		}
	}
	if err := saveSettings(m.Dir, settings); err != nil {
		return fail("saving the settings", err)
	}
	if err := resetRecovery(m.Dir); err != nil {
		return fail("resetting the recovery state", err)
	}
	now := time.Now().UTC().Truncate(time.Second)
	next := Registration{Manager: adapter.Name(), Label: adapter.Label(), DefinitionPath: adapter.DefinitionPath(atLogin),
		AtLogin: atLogin, Live: cfg.Live, FullAccess: cfg.FullAccess, Spec: spec, InstalledAt: now, UpdatedAt: now}
	if reg != nil && !reg.InstalledAt.IsZero() {
		next.InstalledAt = reg.InstalledAt
	}
	// The worker checks the registration, so record it before starting.
	if err := saveRegistration(m.Dir, next); err != nil {
		return fail("saving the registration", err)
	}
	if err := adapter.Install(ctx, spec, definition); err != nil {
		return fail("registering with "+adapter.Name(), err)
	}
	if err := adapter.SetLogin(ctx, spec, definition, atLogin); err != nil {
		return fail("setting the login policy", err)
	}
	if err := adapter.Start(ctx, spec); err != nil {
		return fail("starting the service", err)
	}
	meta, err := m.waitReady(ctx, adapter, cfg.ReadyTimeout, previousID)
	if err != nil {
		return fail("waiting for the service to become ready", err)
	}
	endOperation(m.Dir)
	verb := "installed"
	if !first {
		verb = "updated"
	}
	fmt.Fprintf(m.Out, "RunFoundry was %s as a %s user service and is running.\n\n", verb, adapter.Name())
	m.printDetails(*meta, false)
	fmt.Fprintf(m.Out, "Start at login  %s\n\n", onOff(atLogin))
	if meta.FullAccess {
		fmt.Fprint(m.Out, "Warning: AI providers can edit files and execute commands unattended,\nwithout sandbox or permission checks.\n"+
			"Disable with runfoundry service install --no-full-access\n\n")
	}
	if !settings.AuthRequired {
		fmt.Fprintln(m.Out, "Sign in from this user's browser with runfoundry open.")
	}
	fmt.Fprintln(m.Out, "Check it with runfoundry service status; stop it with runfoundry stop.")
	return ExitOK
}

// unreproducibleEnv lists integration variables set in this shell that the
// managed service would silently lose.
func unreproducibleEnv(secrets ManagedSecrets) []string {
	var missing []string
	check := func(name, managed string) {
		if value := strings.TrimSpace(os.Getenv(name)); value != "" && value != managed {
			missing = append(missing, name)
		}
	}
	check(config.EnvSignalURL, secrets.SignalURL)
	check(config.EnvSignalAccount, secrets.SignalAccount)
	check(config.EnvSignalAttachmentsDir, secrets.SignalAttachmentsDir)
	return missing
}

// describeInstall shows the effective access mode, and what changes,
// before anything is activated.
func (m *Manager) describeInstall(adapter NativeAdapter, reg *Registration, cfg config.Config, atLogin bool, previous *config.ServiceSettings) {
	fmt.Fprintf(m.Out, "Installing RunFoundry with %s: %s, full access %s, start at login %s.\n",
		adapter.Name(), modeName(cfg.Live), enabled(cfg.FullAccess), onOff(atLogin))
	if reg != nil && reg.FullAccess != cfg.FullAccess {
		fmt.Fprintf(m.Out, "Full access changes from %s to %s.\n", enabled(reg.FullAccess), enabled(cfg.FullAccess))
	} else if reg == nil && previous != nil && previous.FullAccess && !cfg.FullAccess {
		fmt.Fprintln(m.Out, "Full access is off for the unattended service; pass --full-access to allow it.")
	}
}

type installSnapshot struct {
	reg           *Registration
	definition    []byte
	settings      []byte
	wasActive     bool
	wasRegistered bool
}

// rollbackInstall restores the registration, settings and running state
// from before a failed install.
func (m *Manager) rollbackInstall(ctx context.Context, adapter NativeAdapter, snap installSnapshot, cfg config.Config) int {
	var problems []string
	note := func(what string, err error) {
		if err != nil {
			problems = append(problems, fmt.Sprintf("%s: %v", what, err))
		}
	}
	if state, err := adapter.Inspect(ctx); err == nil && state.Active {
		note("stop the new service", m.nativeStop(ctx, adapter, cfg.StopTimeout))
	}
	note("restore the settings", restoreSettingsRaw(m.Dir, snap.settings))
	if snap.reg == nil {
		if !snap.wasRegistered {
			note("remove the new registration", adapter.Uninstall(ctx))
		}
		os.Remove(filepath.Join(m.Dir, registrationFile))
	} else {
		definition := snap.definition
		if definition == nil {
			definition, _ = adapter.Render(snap.reg.Spec)
		}
		note("restore the previous registration", adapter.Install(ctx, snap.reg.Spec, definition))
		note("restore the login policy", adapter.SetLogin(ctx, snap.reg.Spec, definition, snap.reg.AtLogin))
		note("restore the registration record", saveRegistration(m.Dir, *snap.reg))
		// launchd starts a job when it loads it; keep a stopped service stopped.
		if !snap.wasActive {
			note("keep the previous service stopped", m.nativeStop(ctx, adapter, cfg.StopTimeout))
		} else {
			resetRecovery(m.Dir)
			if err := adapter.Start(ctx, snap.reg.Spec); err != nil {
				note("restart the previous service", err)
			} else if _, err := m.waitReady(ctx, adapter, cfg.ReadyTimeout, ""); err != nil {
				note("restart the previous service", err)
			}
		}
	}
	if len(problems) == 0 {
		endOperation(m.Dir)
		fmt.Fprintln(m.Err, "The previous state was restored. See runfoundry logs for details.")
		return ExitFailed
	}
	fmt.Fprintf(m.Err, "The previous state could not be fully restored:\n  %s\n"+
		"RunFoundry is partly installed. Run runfoundry service install again to repair it,\n"+
		"or runfoundry service uninstall to remove it. start is blocked until then.\n", strings.Join(problems, "\n  "))
	return ExitFailed
}

func readDefinition(path string) []byte {
	data, err := os.ReadFile(path)
	if err != nil {
		return nil
	}
	return data
}

// nativeStop stops the managed job and waits for the instance lock, so no
// other instance can start while the old one still shuts down.
func (m *Manager) nativeStop(ctx context.Context, adapter NativeAdapter, timeout time.Duration) error {
	if err := adapter.Stop(ctx); err != nil {
		return err
	}
	waitCtx, cancel := context.WithTimeout(ctx, timeout)
	defer cancel()
	lock, err := waitLock(waitCtx, filepath.Join(m.Dir, lockFile), 100*time.Millisecond)
	if err != nil {
		return fmt.Errorf("RunFoundry still holds its lock %s after the stop; check runfoundry logs", timeout)
	}
	removeInstanceFiles(m.Dir)
	lock.Unlock()
	return nil
}

// waitReady waits until the managed instance answers HTTP, is a new
// instance (not previousID) and is the process the manager runs.
func (m *Manager) waitReady(ctx context.Context, adapter NativeAdapter, timeout time.Duration, previousID string) (*Metadata, error) {
	deadline := time.Now().Add(timeout)
	for {
		if rec := loadRecovery(m.Dir); rec.Suspended {
			return nil, fmt.Errorf("the service stopped recovering: %s", rec.Reason)
		}
		state, meta := m.probe(ctx)
		if state == StateRunning && meta != nil && meta.InstanceID != previousID {
			native, err := adapter.Inspect(ctx)
			if err != nil {
				return nil, err
			}
			if !native.Active {
				return nil, fmt.Errorf("an instance answers, but %s does not run the service", adapter.Name())
			}
			if native.PID > 0 && native.PID != meta.PID {
				return nil, fmt.Errorf("the running instance (PID %d) is not the process %s manages (PID %d)", meta.PID, adapter.Name(), native.PID)
			}
			return meta, nil
		}
		if time.Now().After(deadline) {
			if state == StateStopped {
				return nil, fmt.Errorf("the service did not start within %s; see runfoundry logs and %s", timeout, filepath.Join(m.Dir, logsDir, crashFile))
			}
			return nil, fmt.Errorf("the service is %s, not ready, after %s", state, timeout)
		}
		select {
		case <-ctx.Done():
			return nil, ctx.Err()
		case <-time.After(200 * time.Millisecond):
		}
	}
}

// uninstall stops the managed service, verifies the lock is released and
// removes the owned registration. Settings, secrets, logs and data stay.
func (m *Manager) uninstall(ctx context.Context, adapter NativeAdapter, timeout time.Duration) int {
	if err := adapter.Available(ctx); err != nil {
		fmt.Fprintf(m.Err, "error: %v\nNothing was removed.\n", err)
		return ExitFailed
	}
	if err := checkForeign(adapter.DefinitionPaths()); err != nil {
		fmt.Fprintf(m.Err, "error: %v\nNothing was removed.\n", err)
		return ExitFailed
	}
	reg, regErr := loadRegistration(m.Dir)
	state, err := adapter.Inspect(ctx)
	if err != nil {
		fmt.Fprintf(m.Err, "error: cannot inspect the %s registration: %v\nNothing was removed.\n", adapter.Name(), err)
		return ExitFailed
	}
	if reg == nil && regErr == nil && !state.Registered && !state.Active && interruptedOperation(m.Dir) == nil {
		fmt.Fprintln(m.Out, "RunFoundry is not installed as a native service; nothing to remove.")
		return ExitOK
	}
	if err := beginOperation(m.Dir, "uninstall"); err != nil {
		fmt.Fprintf(m.Err, "error: %v\n", err)
		return ExitFailed
	}
	if state.Active {
		fmt.Fprintln(m.Out, "Stopping RunFoundry…")
		if err := m.nativeStop(ctx, adapter, timeout); err != nil {
			fmt.Fprintf(m.Err, "error: %v\nThe registration was kept; run runfoundry service uninstall again.\n", err)
			return ExitFailed
		}
	}
	if err := adapter.Uninstall(ctx); err != nil {
		fmt.Fprintf(m.Err, "error: removing the %s registration failed: %v\nRun runfoundry service uninstall again.\n", adapter.Name(), err)
		return ExitFailed
	}
	if after, err := adapter.Inspect(ctx); err != nil || after.Registered || after.Active {
		fmt.Fprintf(m.Err, "error: %s still reports the service after removal (%v); run runfoundry service uninstall again.\n", adapter.Name(), err)
		return ExitFailed
	}
	os.Remove(filepath.Join(m.Dir, registrationFile))
	os.Remove(filepath.Join(m.Dir, recoveryFile))
	endOperation(m.Dir)
	fmt.Fprintf(m.Out, "RunFoundry was removed from %s.\n\n"+
		"Settings, %s, logs and run data were kept.\nrunfoundry start runs it as a standalone background service again.\n",
		adapter.Name(), secretsFile)
	return ExitOK
}

// setLogin turns starting at login on or off, keeping the job running or
// stopped as it is.
func (m *Manager) setLogin(ctx context.Context, adapter NativeAdapter, atLogin bool) int {
	reg, err := loadRegistration(m.Dir)
	if err != nil {
		fmt.Fprintf(m.Err, "error: %v\n", err)
		return ExitFailed
	}
	if reg == nil {
		fmt.Fprintln(m.Err, "RunFoundry is not installed as a native service; run runfoundry service install"+
			map[bool]string{true: " --at-login", false: ""}[atLogin]+" first.")
		return ExitUsage
	}
	if err := adapter.Available(ctx); err != nil {
		fmt.Fprintf(m.Err, "error: %v\n", err)
		return ExitFailed
	}
	if reg.AtLogin == atLogin {
		if state, err := adapter.Inspect(ctx); err == nil && state.AtLogin == atLogin {
			fmt.Fprintf(m.Out, "Starting at login is already %s.\n", onOff(atLogin))
			return ExitOK
		}
	}
	spec := reg.Spec
	spec.AtLogin = atLogin
	definition, err := adapter.Render(spec)
	if err != nil {
		fmt.Fprintf(m.Err, "error: %v\n", err)
		return ExitFailed
	}
	if err := adapter.SetLogin(ctx, spec, definition, atLogin); err != nil {
		fmt.Fprintf(m.Err, "error: %v\nThe login setting was not changed.\n", err)
		adapter.SetLogin(ctx, reg.Spec, definition, reg.AtLogin)
		return ExitFailed
	}
	if state, err := adapter.Inspect(ctx); err != nil || state.AtLogin != atLogin {
		fmt.Fprintf(m.Err, "error: %s does not report the new login setting (%v)\n", adapter.Name(), err)
		return ExitFailed
	}
	reg.AtLogin, reg.Spec, reg.DefinitionPath = atLogin, spec, adapter.DefinitionPath(atLogin)
	reg.UpdatedAt = time.Now().UTC().Truncate(time.Second)
	if err := saveRegistration(m.Dir, *reg); err != nil {
		fmt.Fprintf(m.Err, "error: %v\n", err)
		return ExitFailed
	}
	fmt.Fprintf(m.Out, "Starting at login is now %s. The service's current state did not change.\n", onOff(atLogin))
	return ExitOK
}

func onOff(on bool) string {
	if on {
		return "Enabled"
	}
	return "Disabled"
}

// nativeState combines the registration, the manager and the instance into
// one of the service states, plus absent.
func (m *Manager) nativeState(ctx context.Context, adapter NativeAdapter) (string, NativeState, *Metadata, error) {
	native, err := adapter.Inspect(ctx)
	if err != nil {
		return StateUnknown, native, nil, err
	}
	reg, _ := loadRegistration(m.Dir)
	state, meta := m.probe(ctx)
	if !native.Registered && reg == nil && !native.Active {
		return StateAbsent, native, meta, nil
	}
	switch {
	case native.Active && state == StateStopped:
		state = StateStarting
	case !native.Active && state != StateStopped:
		// An instance runs, but not under the native manager.
		state = StateUnknown
	}
	return state, native, meta, nil
}

// nativeStatus prints the native service report. It returns ExitOK only
// for a verified healthy managed instance.
func (m *Manager) nativeStatus(ctx context.Context, adapter NativeAdapter) int {
	if err := adapter.Available(ctx); err != nil {
		fmt.Fprintf(m.Out, "RunFoundry service\n\nManager         unavailable\n\n%v\n", err)
		return ExitFailed
	}
	state, native, meta, err := m.nativeState(ctx, adapter)
	reg, regErr := loadRegistration(m.Dir)
	settings, _ := LoadSettings(m.Dir)
	rec := loadRecovery(m.Dir)
	row := func(name, value string) { fmt.Fprintf(m.Out, "%-15s %s\n", name, value) }
	fmt.Fprint(m.Out, "RunFoundry service\n\n")
	row("Manager", adapter.Name())
	registration := "Absent"
	switch {
	case regErr != nil:
		registration = "Damaged (" + regErr.Error() + ")"
	case native.Registered && reg != nil:
		registration = "Installed"
	case native.Registered:
		registration = "Installed (no registration record; run runfoundry service install)"
	case reg != nil:
		registration = "Definition missing (run runfoundry service install)"
	}
	row("Registration", registration)
	row("Status", state)
	health := "-"
	switch state {
	case StateRunning:
		health = "Healthy"
	case StateUnhealthy:
		health = "Not answering HTTP requests"
	case StateUnknown:
		health = "Unknown"
		if err != nil {
			health += " (" + err.Error() + ")"
		} else if !native.Active {
			health += " (a standalone instance runs; stop it with runfoundry stop)"
		}
	}
	row("Health", health)
	if state != StateAbsent {
		row("Start at login", onOff(native.AtLogin))
		recovery := "Enabled"
		if rec.Suspended {
			recovery = "Suspended: " + rec.Reason + " (runfoundry start resumes it)"
		} else if rec.Failures > 0 {
			recovery = fmt.Sprintf("Enabled (%d recent failure(s) of %d allowed)", rec.Failures, maxFailures)
		}
		row("Recovery", recovery)
	}
	switch {
	case meta != nil && meta.Address != "":
		row("Full access", enabled(meta.FullAccess))
	case reg != nil:
		row("Full access", enabled(reg.FullAccess))
	case settings != nil:
		row("Full access", enabled(settings.FullAccess))
	}
	if meta != nil {
		if url := meta.URL(); url != "" {
			row("URL", url)
		}
		row("PID", fmt.Sprint(meta.PID))
	} else if native.Detail != "" && state != StateAbsent {
		row("Manager state", native.Detail)
	}
	if marker := interruptedOperation(m.Dir); marker != nil {
		fmt.Fprintf(m.Out, "\nA service %s was interrupted. Run runfoundry service install (or uninstall) to repair it.\n", marker.Operation)
	}
	if state == StateRunning && native.Active && reg != nil {
		return ExitOK
	}
	if state == StateAbsent || state == StateStopped {
		return ExitStopped
	}
	return ExitFailed
}

// managedStart starts the installed native service and verifies it. The
// caller holds the lifecycle lock.
func (m *Manager) managedStart(ctx context.Context, adapter NativeAdapter, reg *Registration, cfg config.Config) int {
	if !m.managedPreflight(ctx, adapter, reg, cfg) {
		return ExitUsage
	}
	state, err := adapter.Inspect(ctx)
	if err != nil {
		fmt.Fprintf(m.Err, "error: cannot inspect the %s service: %v\n", adapter.Name(), err)
		return ExitFailed
	}
	held, err := isLocked(filepath.Join(m.Dir, lockFile))
	if err != nil {
		fmt.Fprintf(m.Err, "error: %v\n", err)
		return ExitFailed
	}
	if held && !state.Active {
		return m.printAlreadyRunning(m.liveMetadata(ctx), cfg)
	}
	if state.Active {
		if probe, meta := m.probe(ctx); probe == StateRunning && meta != nil {
			fmt.Fprintf(m.Out, "RunFoundry is already running under %s.\n\n", adapter.Name())
			m.printDetails(*meta, true)
			return ExitOK
		}
	}
	if err := resetRecovery(m.Dir); err != nil {
		fmt.Fprintf(m.Err, "error: %v\n", err)
		return ExitFailed
	}
	if err := adapter.Start(ctx, reg.Spec); err != nil {
		fmt.Fprintf(m.Err, "RunFoundry failed to start under %s: %v\n", adapter.Name(), err)
		return ExitFailed
	}
	meta, err := m.waitReady(ctx, adapter, cfg.ReadyTimeout, "")
	if err != nil {
		fmt.Fprintf(m.Err, "RunFoundry failed to start under %s: %v\n", adapter.Name(), err)
		return ExitFailed
	}
	fmt.Fprintf(m.Out, "RunFoundry started successfully under %s.\n\n", adapter.Name())
	m.printDetails(*meta, false)
	fmt.Fprintln(m.Out, "\nSign in with runfoundry open; stop with runfoundry stop.")
	return ExitOK
}

// managedPreflight refuses runtime changes and configuration the worker
// would reject, before anything is stopped or started.
func (m *Manager) managedPreflight(ctx context.Context, adapter NativeAdapter, reg *Registration, cfg config.Config) bool {
	if given := explicitServerSettings(cfg); len(given) > 0 {
		fmt.Fprintf(m.Err, "error: RunFoundry is managed by %s and runs with the settings of runfoundry service install;\n"+
			"%s cannot change them (given: %s). Run runfoundry service install with the new settings instead.\n"+
			"Nothing was stopped or started.\n", adapter.Name(), cfg.Command, strings.Join(given, ", "))
		return false
	}
	if marker := interruptedOperation(m.Dir); marker != nil {
		fmt.Fprintf(m.Err, "error: a service %s was interrupted. Run runfoundry service install (or uninstall) to repair it first.\n", marker.Operation)
		return false
	}
	if err := adapter.Available(ctx); err != nil {
		fmt.Fprintf(m.Err, "error: %v\n", err)
		return false
	}
	if _, err := managedConfig(m.Dir, reg); err != nil {
		fmt.Fprintf(m.Err, "error: the managed service cannot start: %v\nNothing was stopped or started.\n", err)
		return false
	}
	return true
}

// managedStop stops the native service so it is not respawned.
func (m *Manager) managedStop(ctx context.Context, adapter NativeAdapter, timeout time.Duration, quiet bool) int {
	state, err := adapter.Inspect(ctx)
	if err != nil {
		fmt.Fprintf(m.Err, "error: cannot inspect the %s service: %v\n", adapter.Name(), err)
		return ExitFailed
	}
	if !state.Active {
		// A standalone instance (started before install) stops as usual.
		return m.stop(ctx, timeout, quiet)
	}
	if !quiet {
		fmt.Fprintln(m.Out, "Stopping RunFoundry…")
	}
	if err := m.nativeStop(ctx, adapter, timeout); err != nil {
		fmt.Fprintf(m.Err, "error: %v\n", err)
		return ExitFailed
	}
	if !quiet {
		fmt.Fprintf(m.Out, "RunFoundry stopped. %s will not restart it until runfoundry start (or the next login, when enabled).\n", adapter.Name())
	}
	return ExitOK
}

// managedRestart validates, stops and starts the native service.
func (m *Manager) managedRestart(ctx context.Context, adapter NativeAdapter, reg *Registration, cfg config.Config) int {
	if !m.managedPreflight(ctx, adapter, reg, cfg) {
		return ExitUsage
	}
	if code := m.managedStop(ctx, adapter, cfg.StopTimeout, true); code != ExitOK {
		return code
	}
	return m.managedStart(ctx, adapter, reg, cfg)
}

// registration returns the native registration, or nil when RunFoundry
// runs standalone. ok is false (after printing why) when it is damaged.
func (m *Manager) registration() (*Registration, bool) {
	reg, err := loadRegistration(m.Dir)
	if err != nil {
		fmt.Fprintf(m.Err, "error: %v\nRun runfoundry service install to repair the native registration, or runfoundry service uninstall.\n", err)
		return nil, false
	}
	return reg, true
}
