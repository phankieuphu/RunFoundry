//go:build unix

package service

import (
	"context"
	"errors"
	"fmt"
	"io"
	"io/fs"
	"net/http"
	"path/filepath"
	"strings"
	"time"

	"runfoundry/config"
)

// Exit codes of the lifecycle commands.
const (
	ExitOK      = 0
	ExitFailed  = 1
	ExitUsage   = 2
	ExitStopped = 3
)

// Manager runs the lifecycle commands for the service profile in Dir.
type Manager struct {
	Dir string
	Out io.Writer
	Err io.Writer
	// Native drives the native service manager; nil uses this system's
	// (systemd on Linux, launchd on macOS).
	Native NativeAdapter
	// Executable is the binary a native service runs; empty uses this one.
	Executable string
}

// NewManager manages the profile in StateDir().
func NewManager(out, errOut io.Writer) (*Manager, error) {
	dir, err := StateDir()
	if err != nil {
		return nil, err
	}
	return &Manager{Dir: dir, Out: out, Err: errOut}, nil
}

// Run carries out cfg.Command and returns the process exit code. run
// serves RunFoundry for start --foreground.
func (m *Manager) Run(ctx context.Context, cfg config.Config, run RunFunc) int {
	if err := ensurePrivateDir(m.Dir); err != nil {
		fmt.Fprintf(m.Err, "RunFoundry state directory %s is unusable: %v\n", m.Dir, err)
		return ExitFailed
	}
	switch cfg.Command {
	case config.CommandService:
		return m.Service(ctx, cfg, run)
	case config.CommandStart:
		if cfg.Foreground {
			if reg, ok := m.registration(); !ok {
				return ExitFailed
			} else if reg != nil {
				fmt.Fprintf(m.Err, "error: RunFoundry is installed as a %s service, so start --foreground would compete with it.\n"+
					"Use runfoundry start (it starts the managed service), or runfoundry service uninstall first.\n", reg.Manager)
				return ExitFailed
			}
			return m.Foreground(ctx, cfg, run)
		}
		// Hold the lifecycle lock before reading the previous settings, so
		// a concurrent restart cannot make this start apply stale ones.
		lock, ok := m.lifecycle(ctx)
		if !ok {
			return ExitFailed
		}
		defer lock.Unlock()
		if code, managed := m.delegate(ctx, cfg); managed {
			return code
		}
		if !m.applySettings(&cfg) {
			return ExitUsage
		}
		return m.start(ctx, cfg)
	case config.CommandRestart:
		lock, ok := m.lifecycle(ctx)
		if !ok {
			return ExitFailed
		}
		defer lock.Unlock()
		if code, managed := m.delegate(ctx, cfg); managed {
			return code
		}
		if !m.applySettings(&cfg) {
			return ExitUsage
		}
		return m.restart(ctx, cfg)
	case config.CommandStop:
		lock, ok := m.lifecycle(ctx)
		if !ok {
			return ExitFailed
		}
		defer lock.Unlock()
		if code, managed := m.delegate(ctx, cfg); managed {
			return code
		}
		return m.stop(ctx, cfg.StopTimeout, false)
	case config.CommandStatus:
		return m.Status(ctx)
	case config.CommandLogs:
		return m.Logs(ctx, cfg.LogLines, cfg.Follow)
	case config.CommandOpen:
		return m.Open(ctx, cfg.URL)
	case config.CommandUpdate:
		return m.Update(ctx, cfg)
	}
	fmt.Fprintf(m.Err, "unsupported command %q\n", cfg.Command)
	return ExitUsage
}

// delegate runs start, stop or restart through the native service manager
// when RunFoundry is installed there. managed is false for a standalone
// profile. The caller holds the lifecycle lock.
func (m *Manager) delegate(ctx context.Context, cfg config.Config) (code int, managed bool) {
	reg, ok := m.registration()
	if !ok {
		return ExitFailed, true
	}
	if reg == nil {
		return 0, false
	}
	adapter, err := m.native()
	if err != nil {
		fmt.Fprintf(m.Err, "error: %v\n", err)
		return ExitFailed, true
	}
	if adapter.Name() != reg.Manager {
		fmt.Fprintf(m.Err, "error: RunFoundry is registered with %s, which this system does not use; run runfoundry service uninstall.\n", reg.Manager)
		return ExitFailed, true
	}
	switch cfg.Command {
	case config.CommandStart:
		return m.managedStart(ctx, adapter, reg, cfg), true
	case config.CommandRestart:
		return m.managedRestart(ctx, adapter, reg, cfg), true
	default:
		return m.managedStop(ctx, adapter, cfg.StopTimeout, false), true
	}
}

// applySettings merges the settings of the previous background start. It
// refuses to go on when they cannot be read, unless the access mode was
// given explicitly: falling back to the defaults could turn a restricted
// service into one with full access.
func (m *Manager) applySettings(cfg *config.Config) bool {
	previous, err := LoadSettings(m.Dir)
	if err != nil {
		if !cfg.HasExplicitAccess() {
			fmt.Fprintf(m.Err, "error: the previous service settings cannot be read (%v).\n"+
				"RunFoundry will not guess its access mode. Start again with the access mode given explicitly,\n"+
				"for example: runfoundry %s -live --no-full-access   (or -live -full-access)\n"+
				"Nothing was stopped or started.\n", err, strings.TrimSpace(cfg.Command+" "+cfg.ServiceAction))
			return false
		}
		fmt.Fprintf(m.Err, "warning: ignoring unreadable previous service settings (%v); using the access mode given explicitly\n", err)
		previous = nil
	}
	if err := cfg.ApplySettings(previous); err != nil {
		fmt.Fprintf(m.Err, "error: %v\nNothing was stopped or started.\n", err)
		return false
	}
	return true
}

// lifecycle serializes start, stop and restart.
func (m *Manager) lifecycle(ctx context.Context) (*fileLock, bool) {
	waitCtx, cancel := context.WithTimeout(ctx, time.Minute)
	defer cancel()
	lock, err := waitLock(waitCtx, filepath.Join(m.Dir, lifecycleLck), 100*time.Millisecond)
	if err != nil {
		fmt.Fprintf(m.Err, "another RunFoundry start, stop or restart is in progress: %v\n", err)
		return nil, false
	}
	return lock, true
}

// Foreground serves RunFoundry attached to the terminal until ctx ends,
// still as the profile's single instance. Once it listens, it prints a
// sign-in link to the terminal (never to a log file).
func (m *Manager) Foreground(ctx context.Context, cfg config.Config, run RunFunc) int {
	err := runInstance(ctx, m.Dir, cfg, run, m.Out, func(message readyMessage) {
		if message.OK && message.Metadata != nil {
			printSignIn(m.Out, message.Metadata.URL(), noLocalSignIn(cfg))
		}
	})
	if errors.Is(err, errAlreadyRunning) {
		meta, _ := readMetadata(m.Dir)
		m.printAlreadyRunning(meta, cfg)
		return ExitFailed
	}
	if err != nil {
		fmt.Fprintln(m.Err, err)
		return ExitFailed
	}
	return ExitOK
}

func (m *Manager) start(ctx context.Context, cfg config.Config) int {
	if err := config.CheckExposure(cfg.Bind, cfg.Live, cfg.FullAccess, cfg.EffectiveAuthToken()); err != nil {
		fmt.Fprintf(m.Err, "error: %v\n", err)
		return ExitUsage
	}
	if running, err := isLocked(filepath.Join(m.Dir, lockFile)); err != nil {
		fmt.Fprintf(m.Err, "error: %v\n", err)
		return ExitFailed
	} else if running {
		meta := m.liveMetadata(ctx)
		return m.printAlreadyRunning(meta, cfg)
	}
	message, err := launch(ctx, m.Dir, cfg)
	switch {
	case errors.Is(err, errTimeout):
		fmt.Fprintf(m.Err, "RunFoundry did not report ready within %s (PID %d). It may still be starting:\n"+
			"check runfoundry status and runfoundry logs.\n", cfg.ReadyTimeout, message.Metadata.PID)
		return ExitFailed
	case err != nil:
		fmt.Fprintf(m.Err, "RunFoundry failed to start: %v\n", err)
		return ExitFailed
	case message.Code == codeAlreadyRunning:
		return m.printAlreadyRunning(message.Metadata, cfg)
	case !message.OK || message.Metadata == nil:
		fmt.Fprintf(m.Err, "RunFoundry failed to start: %s\n\nSee runfoundry logs (and %s) for details.\n",
			Redact(message.Error), filepath.Join(m.Dir, logsDir, crashFile))
		return ExitFailed
	}
	if err := saveSettings(m.Dir, cfg.Settings()); err != nil {
		fmt.Fprintf(m.Err, "warning: could not save the service settings for restart: %v\n", err)
	}
	meta := message.Metadata
	fmt.Fprintf(m.Out, "RunFoundry started successfully.\n\n")
	m.printDetails(*meta, false)
	printSignIn(m.Out, meta.URL(), noLocalSignIn(cfg))
	if meta.FullAccess {
		fmt.Fprint(m.Out, "\nWarning: AI providers can edit files and execute commands\nwithout sandbox or permission checks.\n\n"+
			"Disable with runfoundry restart --no-full-access\n")
	} else {
		fmt.Fprintln(m.Out)
	}
	fmt.Fprintln(m.Out, "Stop with runfoundry stop")
	return ExitOK
}

// printAlreadyRunning reports the running instance; it fails when the
// running access settings differ from the requested ones.
func (m *Manager) printAlreadyRunning(meta *Metadata, requested config.Config) int {
	fmt.Fprintf(m.Out, "RunFoundry is already running.\n\n")
	if meta == nil {
		fmt.Fprintf(m.Out, "State dir  %s\n\nUse runfoundry status for details.\n", m.Dir)
		return ExitOK
	}
	if url := meta.URL(); url != "" {
		fmt.Fprintf(m.Out, "URL  %s\n", url)
	}
	fmt.Fprintf(m.Out, "PID  %d\n\n", meta.PID)
	code := ExitOK
	if meta.Address != "" && (meta.Live != requested.Live || meta.FullAccess != requested.FullAccess) {
		fmt.Fprintf(m.Out, "The running service uses %s with full access %s,\nnot the requested %s with full access %s.\n\n",
			modeName(meta.Live), enabled(meta.FullAccess), modeName(requested.Live), enabled(requested.FullAccess))
		code = ExitFailed
	}
	fmt.Fprintln(m.Out, "Use runfoundry restart to apply configuration changes.")
	return code
}

func (m *Manager) printDetails(meta Metadata, withStart bool) {
	if url := meta.URL(); url != "" {
		fmt.Fprintf(m.Out, "URL          %s\n", url)
	}
	fmt.Fprintf(m.Out, "Mode         %s\n", modeName(meta.Live))
	fmt.Fprintf(m.Out, "Full access  %s\n", enabled(meta.FullAccess))
	fmt.Fprintf(m.Out, "PID          %d\n", meta.PID)
	if withStart && !meta.StartedAt.IsZero() {
		fmt.Fprintf(m.Out, "Started      %s (up %s)\n", meta.StartedAt.Local().Format(time.RFC3339),
			time.Since(meta.StartedAt).Round(time.Second))
	}
}

func modeName(live bool) string {
	if live {
		return "Live"
	}
	return "Demo"
}

func enabled(on bool) string {
	if on {
		return "ENABLED"
	}
	return "disabled"
}

// liveMetadata asks the running instance for its metadata, falling back to
// service.json.
func (m *Manager) liveMetadata(ctx context.Context) *Metadata {
	if response, err := callControl(ctx, m.Dir, opStatus); err == nil && response.Metadata != nil {
		return response.Metadata
	}
	meta, _ := readMetadata(m.Dir)
	return meta
}

// stop asks the running instance to shut down and waits for its lock.
// quiet leaves out the "not running" message (for restart).
func (m *Manager) stop(ctx context.Context, timeout time.Duration, quiet bool) int {
	lockPath := filepath.Join(m.Dir, lockFile)
	running, err := isLocked(lockPath)
	if err != nil {
		fmt.Fprintf(m.Err, "error: %v\n", err)
		return ExitFailed
	}
	if !running {
		removeInstanceFiles(m.Dir)
		if !quiet {
			fmt.Fprintln(m.Out, "RunFoundry is not running.")
		}
		return ExitOK
	}
	stored, _ := readMetadata(m.Dir)
	status, err := callControl(ctx, m.Dir, opStatus)
	if err != nil {
		fmt.Fprintf(m.Err, "RunFoundry holds its lock but does not answer on its control socket (%v).\n"+
			"It was not stopped. If it is still starting, try again in a moment.\n", err)
		return ExitFailed
	}
	// Never stop an instance other than the one the metadata describes.
	if stored != nil && status.Metadata != nil && stored.InstanceID != status.Metadata.InstanceID {
		fmt.Fprintln(m.Err, "The control socket answers for a different instance than service.json describes; not stopping it.")
		return ExitFailed
	}
	if _, err := callControl(ctx, m.Dir, opShutdown); err != nil {
		fmt.Fprintf(m.Err, "RunFoundry did not accept the shutdown request: %v\n", err)
		return ExitFailed
	}
	if !quiet {
		fmt.Fprintln(m.Out, "Stopping RunFoundry…")
	}
	waitCtx, cancel := context.WithTimeout(ctx, timeout)
	defer cancel()
	lock, err := waitLock(waitCtx, lockPath, 100*time.Millisecond)
	if err != nil {
		pid := 0
		if status.Metadata != nil {
			pid = status.Metadata.PID
		}
		fmt.Fprintf(m.Err, "RunFoundry (PID %d) is still shutting down after %s; it keeps its lock, so no other instance\n"+
			"can start. Check runfoundry logs, then run runfoundry stop again.\n", pid, timeout)
		return ExitFailed
	}
	removeInstanceFiles(m.Dir)
	lock.Unlock()
	if !quiet {
		fmt.Fprintln(m.Out, "RunFoundry stopped.")
	}
	return ExitOK
}

// Restart stops the running instance, then starts one with cfg; it takes
// the lifecycle lock itself.
func (m *Manager) Restart(ctx context.Context, cfg config.Config) int {
	lock, ok := m.lifecycle(ctx)
	if !ok {
		return ExitFailed
	}
	defer lock.Unlock()
	return m.restart(ctx, cfg)
}

// restart validates cfg before stopping anything. The caller holds the
// lifecycle lock.
func (m *Manager) restart(ctx context.Context, cfg config.Config) int {
	if err := config.CheckExposure(cfg.Bind, cfg.Live, cfg.FullAccess, cfg.EffectiveAuthToken()); err != nil {
		fmt.Fprintf(m.Err, "error: %v\n", err)
		return ExitUsage
	}
	if code := m.stop(ctx, cfg.StopTimeout, true); code != ExitOK {
		return code
	}
	return m.start(ctx, cfg)
}

// Status reports the service and returns ExitOK when it runs, ExitStopped
// when it does not, and ExitFailed when it is unhealthy or unknown.
func (m *Manager) Status(ctx context.Context) int {
	state, meta := m.probe(ctx)
	switch state {
	case StateStopped:
		fmt.Fprintln(m.Out, "RunFoundry is stopped.")
		if settings, _ := LoadSettings(m.Dir); settings != nil {
			fmt.Fprintf(m.Out, "\nNext start  %s, full access %s\n", modeName(settings.Live), enabled(settings.FullAccess))
		}
		return ExitStopped
	case StateRunning, StateStarting, StateStopping:
		fmt.Fprintf(m.Out, "RunFoundry is %s.\n\n", state)
	case StateUnhealthy:
		fmt.Fprintln(m.Out, "RunFoundry is unhealthy: it runs but does not answer HTTP requests.")
		fmt.Fprintln(m.Out)
	default:
		fmt.Fprintln(m.Out, "RunFoundry state is unknown: it holds its lock but does not answer on its control socket.")
		fmt.Fprintln(m.Out)
	}
	if meta != nil {
		m.printDetails(*meta, true)
	}
	fmt.Fprintf(m.Out, "State dir    %s\n", m.Dir)
	if reg, _ := loadRegistration(m.Dir); reg != nil {
		fmt.Fprintf(m.Out, "Managed by   %s (details: runfoundry service status)\n", reg.Manager)
	}
	if state == StateRunning || state == StateStarting || state == StateStopping {
		return ExitOK
	}
	return ExitFailed
}

// probe determines the service state from the lock, the control socket and
// an HTTP request.
func (m *Manager) probe(ctx context.Context) (string, *Metadata) {
	running, err := isLocked(filepath.Join(m.Dir, lockFile))
	if err != nil {
		return StateUnknown, nil
	}
	if !running {
		return StateStopped, nil
	}
	response, err := callControl(ctx, m.Dir, opStatus)
	if err != nil || response.Metadata == nil {
		meta, _ := readMetadata(m.Dir)
		return StateUnknown, meta
	}
	meta := response.Metadata
	if meta.State != StateRunning || meta.Address == "" {
		return meta.State, meta
	}
	healthCtx, cancel := context.WithTimeout(ctx, 3*time.Second)
	defer cancel()
	request, err := http.NewRequestWithContext(healthCtx, http.MethodGet, meta.URL()+"/api/info", nil)
	if err != nil {
		return StateUnhealthy, meta
	}
	resp, err := http.DefaultClient.Do(request)
	if err != nil {
		return StateUnhealthy, meta
	}
	resp.Body.Close()
	// Any answer, even 401 without a token, shows the server works.
	return StateRunning, meta
}

// noLocalSignIn reports that the service accepts no local sign-in link:
// it requires a bearer token or individual accounts.
func noLocalSignIn(cfg config.Config) bool {
	return cfg.EffectiveAuthToken() != "" || cfg.AuthMode == config.AuthModeMultiUser
}

// Open prints a sign-in link for the running service, or for url when
// given.
func (m *Manager) Open(ctx context.Context, url string) int {
	authRequired := false
	if settings, _ := LoadSettings(m.Dir); settings != nil {
		authRequired = settings.AuthRequired
		if settings.AuthMode == config.AuthModeMultiUser {
			fmt.Fprintln(m.Err, "This RunFoundry uses individual accounts (-auth-mode multi_user): sign in on its web page with your username and password.")
			return ExitUsage
		}
	}
	if url == "" {
		state, meta := m.probe(ctx)
		if meta == nil || meta.URL() == "" || state == StateStopped {
			fmt.Fprintln(m.Err, "RunFoundry is not running. Start it with runfoundry start, or pass -url for a server started another way.")
			return ExitStopped
		}
		url = meta.URL()
	}
	return openSignIn(m.Out, m.Err, url, authRequired)
}

// Logs prints the last lines of the service log, then follows it until ctx
// ends when follow is set.
func (m *Manager) Logs(ctx context.Context, lines int, followLog bool) int {
	path := filepath.Join(m.Dir, logsDir, logFile)
	tail, err := tailLines(path, lines)
	if errors.Is(err, fs.ErrNotExist) {
		if !followLog {
			fmt.Fprintf(m.Out, "No service logs yet (%s).\n", path)
			return ExitOK
		}
	} else if err != nil {
		fmt.Fprintf(m.Err, "read logs: %v\n", err)
		return ExitFailed
	}
	for _, line := range tail {
		fmt.Fprintln(m.Out, Redact(line))
	}
	if !followLog {
		return ExitOK
	}
	if err := follow(ctx, path, m.Out, 300*time.Millisecond); err != nil {
		fmt.Fprintf(m.Err, "follow logs: %v\n", err)
		return ExitFailed
	}
	return ExitOK
}
