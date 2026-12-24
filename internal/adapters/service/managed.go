//go:build unix

package service

import (
	"context"
	"errors"
	"fmt"
	"log"
	"log/slog"
	"os"
	"os/signal"
	"path/filepath"
	"syscall"
	"time"

	"runfoundry/config"
)

// managedConfig builds the configuration of the natively managed service
// from the saved settings, the registration and managed-secrets.json only:
// never from the environment or an interactive shell. The worker and every
// preflight check use it, so a configuration that would fail at the next
// (re)start is refused before a healthy service is stopped.
func managedConfig(dir string, reg *Registration) (config.Config, error) {
	settings, err := LoadSettings(dir)
	if err != nil {
		return config.Config{}, err
	}
	if settings == nil {
		return config.Config{}, fmt.Errorf("the managed service has no saved settings (%s); run runfoundry service install", settingsFile)
	}
	secrets, err := loadManagedSecrets(dir)
	if err != nil {
		return config.Config{}, err
	}
	cfg := config.Config{Command: config.CommandStart, Managed: true,
		Live: settings.Live, FullAccess: settings.FullAccess, Bind: settings.Bind, Port: settings.Port,
		WorkflowsDir: settings.WorkflowsDir, MaxParallel: settings.MaxParallel, Timeout: settings.Timeout,
		AuthToken: secrets.AuthToken, Database: secrets.DatabaseURL,
		SignalURL: secrets.SignalURL, SignalAccount: secrets.SignalAccount, SignalAttachmentsDir: secrets.SignalAttachmentsDir,
		ReadyTimeout: config.DefaultReadyTimeout, StopTimeout: config.DefaultStopTimeout}
	if cfg.Bind == "" {
		cfg.Bind = "127.0.0.1"
	}
	if cfg.MaxParallel < 1 {
		cfg.MaxParallel = 4
	}
	if cfg.Timeout <= 0 {
		cfg.Timeout = 2 * time.Minute
	}
	if err := checkManagedConfig(cfg, settings, reg); err != nil {
		return config.Config{}, err
	}
	return cfg, nil
}

// checkManagedConfig refuses settings the managed service must not run with.
func checkManagedConfig(cfg config.Config, settings *config.ServiceSettings, reg *Registration) error {
	if cfg.Port < 0 || cfg.Port > 65535 {
		return fmt.Errorf("port %d is out of range", cfg.Port)
	}
	if cfg.FullAccess && !cfg.Live {
		return errors.New("full access needs live providers")
	}
	// The registration records the access mode the user consented to; a
	// settings file changed behind its back must not widen it.
	if reg != nil && (reg.FullAccess != cfg.FullAccess || reg.Live != cfg.Live) {
		return fmt.Errorf("the saved settings (%s, full access %s) differ from the installed service (%s, full access %s); "+
			"run runfoundry service install with the access mode you want", modeName(cfg.Live), enabled(cfg.FullAccess),
			modeName(reg.Live), enabled(reg.FullAccess))
	}
	if settings != nil {
		if settings.AuthRequired && cfg.AuthToken == "" {
			return fmt.Errorf("the service requires an auth token, but %s has no \"authToken\"", secretsFile)
		}
		if settings.DatabaseFingerprint != "" && config.DatabaseFingerprint(cfg.EffectiveDatabase()) != settings.DatabaseFingerprint {
			return fmt.Errorf("the database in %s is not the one the service was installed with; set \"databaseUrl\" to it, "+
				"or reinstall to switch databases deliberately", secretsFile)
		}
	}
	if err := config.CheckExposure(cfg.Bind, cfg.Live, cfg.FullAccess, cfg.AuthToken); err != nil {
		return err
	}
	if cfg.WorkflowsDir != "" {
		if !filepath.IsAbs(cfg.WorkflowsDir) {
			return fmt.Errorf("the workflows directory %q must be absolute", cfg.WorkflowsDir)
		}
		if info, err := os.Stat(cfg.WorkflowsDir); err != nil || !info.IsDir() {
			return fmt.Errorf("the workflows directory %s is not available", cfg.WorkflowsDir)
		}
	}
	if cfg.SignalAttachmentsDir != "" && !filepath.IsAbs(cfg.SignalAttachmentsDir) {
		return fmt.Errorf("signalAttachmentsDir %q must be absolute", cfg.SignalAttachmentsDir)
	}
	return nil
}

// Exit codes of the managed worker. exitSuspended is a successful exit, so
// neither systemd (Restart=on-failure) nor launchd (KeepAlive on
// unsuccessful exit) restarts a worker that gave up deliberately.
const (
	exitWorkerOK        = 0
	exitWorkerFailed    = 1
	exitWorkerSuspended = 0
)

// ambientSecrets are environment variables the worker never uses: its
// credentials come only from managed-secrets.json.
var ambientSecrets = []string{config.EnvAuthToken, "RUNFOUNDRY_DATABASE_URL", "DATABASE_URL",
	config.EnvSignalURL, config.EnvSignalAccount, config.EnvSignalAttachmentsDir, config.EnvLive, config.EnvFullAccess}

// runWorker is the worker systemd or launchd runs (runfoundry service
// run). It serves RunFoundry in the foreground as the single instance of
// the profile in dir and returns the exit status for the native manager.
// It never prints a sign-in link: its output goes to the redacting log.
func runWorker(dir string, run RunFunc) int {
	for _, name := range ambientSecrets {
		os.Unsetenv(name)
	}
	if err := ensurePrivateDir(dir); err != nil {
		// stderr goes to crash.log, never to the journal.
		fmt.Fprintf(os.Stderr, "runfoundry service run: %s\n", Redact(err.Error()))
		return exitWorkerFailed
	}
	logs, err := OpenLog(filepath.Join(dir, logsDir, logFile), MaxLogBytes, KeptLogFiles)
	if err != nil {
		fmt.Fprintf(os.Stderr, "runfoundry service run: %s\n", Redact(err.Error()))
		return exitWorkerFailed
	}
	defer logs.Close()
	slog.SetDefault(slog.New(slog.NewJSONHandler(logs, nil)))
	log.SetOutput(logs)

	signal.Ignore(syscall.SIGHUP, syscall.SIGPIPE)
	ctx, stop := signal.NotifyContext(context.Background(), syscall.SIGTERM, syscall.SIGINT)
	defer stop()
	return runManaged(ctx, dir, run, logs)
}

// runManaged is RunManaged after logging is set up.
func runManaged(ctx context.Context, dir string, run RunFunc, logs *RotatingWriter) int {
	suspend := func(state recoveryState, reason string) int {
		state.Running, state.Suspended, state.Reason = false, true, reason
		saveRecovery(dir, state)
		slog.Error("automatic recovery suspended", "reason", reason)
		return exitWorkerSuspended
	}
	state := loadRecovery(dir)
	if state.Suspended {
		slog.Warn("not starting: automatic recovery is suspended until runfoundry start", "reason", state.Reason)
		return exitWorkerSuspended
	}
	reg, err := loadRegistration(dir)
	if err == nil && reg == nil {
		err = errors.New("RunFoundry has no native registration; run runfoundry service install")
	}
	if err != nil {
		return suspend(state, Redact(err.Error()))
	}
	cfg, err := managedConfig(dir, reg)
	if err != nil {
		// Retrying cannot fix the configuration.
		return suspend(state, "invalid configuration: "+Redact(err.Error()))
	}
	now := time.Now().UTC().Truncate(time.Second)
	if state.Running {
		// The previous worker died without recording its exit.
		state.Failures++
		state.LastFailure = now
	}
	if state.Failures >= maxFailures {
		return suspend(state, fmt.Sprintf("RunFoundry failed %d times in a row", state.Failures))
	}
	state.Running, state.LastStart = true, now
	if err := saveRecovery(dir, state); err != nil {
		slog.Error("cannot record recovery state", "error", err)
		return exitWorkerFailed
	}

	finished := make(chan struct{})
	defer close(finished)
	report := func(message readyMessage) {
		if !message.OK {
			return
		}
		go func() {
			select {
			case <-time.After(healthyAfter):
				current := loadRecovery(dir)
				current.Failures = 0
				saveRecovery(dir, current)
			case <-finished:
			}
		}()
	}
	slog.Info("managed service starting", "pid", os.Getpid(), "live", cfg.Live, "full_access", cfg.FullAccess)
	err = runInstance(ctx, dir, cfg, run, logs, report)
	state = loadRecovery(dir)
	state.Running = false
	switch {
	case errors.Is(err, errAlreadyRunning):
		return suspend(state, "another RunFoundry instance owns this profile; stop it with runfoundry stop, then run runfoundry start")
	case err != nil:
		state.Failures++
		state.LastFailure = time.Now().UTC().Truncate(time.Second)
		slog.Error("managed service stopped with an error", "error", err, "failures", state.Failures)
		if state.Failures >= maxFailures {
			return suspend(state, fmt.Sprintf("RunFoundry failed %d times in a row; last error: %s", state.Failures, Redact(err.Error())))
		}
		saveRecovery(dir, state)
		return exitWorkerFailed
	}
	saveRecovery(dir, state)
	slog.Info("managed service stopped")
	return exitWorkerOK
}
