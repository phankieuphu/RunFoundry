//go:build unix

package service

import (
	"context"
	"fmt"
	"os"
	"os/exec"
	"path/filepath"

	"runfoundry/config"
	"runfoundry/internal/adapters/updater"
)

// Update checks for and installs a newer RunFoundry binary, then safely
// restarts the running service (or refreshes the native service registration
// when Homebrew moves the binary to a new Cellar path) using the new binary.
func (m *Manager) Update(ctx context.Context, cfg config.Config) int {
	return m.updateWith(ctx, cfg, updater.Options{})
}

func (m *Manager) updateWith(ctx context.Context, cfg config.Config, opts updater.Options) int {
	if opts.CurrentVersion == "" {
		opts.CurrentVersion = config.Version
	}
	if opts.TargetVersion == "" {
		opts.TargetVersion = cfg.UpdateVersion
	}
	opts.CheckOnly = cfg.UpdateCheck
	opts.Force = cfg.UpdateForce
	if opts.Executable == "" {
		opts.Executable = m.Executable
	}
	if opts.Out == nil {
		opts.Out = m.Out
	}
	if opts.Err == nil {
		opts.Err = m.Err
	}

	res, err := updater.Run(ctx, opts)
	if err != nil {
		fmt.Fprintf(m.Err, "error: %v\n", err)
		return ExitFailed
	}
	if !res.Updated {
		return ExitOK
	}

	reg, regErr := loadRegistration(m.Dir)
	running, lockErr := isLocked(filepath.Join(m.Dir, lockFile))
	if lockErr != nil {
		fmt.Fprintf(m.Out, "Updated to %s, but could not check whether RunFoundry is running (%v).\n"+
			"Restart manually with runfoundry restart if it is running.\n", res.LatestVersion, lockErr)
		return ExitOK
	}
	if regErr != nil {
		fmt.Fprintf(m.Out, "Updated to %s, but the native service registration could not be read (%v).\n"+
			"Run runfoundry service status to inspect it.\n", res.LatestVersion, regErr)
		return ExitOK
	}

	if cfg.UpdateNoRestart {
		switch {
		case reg != nil && res.ExecutableChanged:
			fmt.Fprintf(m.Out, "Run runfoundry service install to point the %s service at %s.\n", reg.Manager, res.Executable)
		case running:
			fmt.Fprintln(m.Out, "Restart with runfoundry restart to use the new version.")
		}
		return ExitOK
	}

	if reg != nil {
		if res.ExecutableChanged {
			fmt.Fprintf(m.Out, "\nUpdating %s service registration to use %s…\n", reg.Manager, res.Executable)
			return m.execUpdated(ctx, res.Executable,
				config.CommandService, config.ServiceInstall,
				"-stop-timeout", cfg.StopTimeout.String(),
				"-ready-timeout", cfg.ReadyTimeout.String())
		}
		if !running {
			fmt.Fprintf(m.Out, "RunFoundry is stopped; the next start will use %s.\n", res.LatestVersion)
			return ExitOK
		}
		fmt.Fprintf(m.Out, "\nRestarting RunFoundry (%s)…\n", reg.Manager)
		return m.execUpdated(ctx, res.Executable,
			config.CommandRestart,
			"-stop-timeout", cfg.StopTimeout.String(),
			"-ready-timeout", cfg.ReadyTimeout.String())
	}

	if !running {
		fmt.Fprintln(m.Out, "Start RunFoundry with runfoundry.")
		return ExitOK
	}

	if reason := m.cannotAutoRestartStandalone(); reason != "" {
		fmt.Fprintf(m.Out, "\nBinary updated, but the running service was not restarted automatically:\n%s\n", reason)
		return ExitOK
	}
	fmt.Fprintln(m.Out, "\nRestarting RunFoundry…")
	return m.execUpdated(ctx, res.Executable,
		config.CommandRestart,
		"-stop-timeout", cfg.StopTimeout.String(),
		"-ready-timeout", cfg.ReadyTimeout.String())
}

func (m *Manager) cannotAutoRestartStandalone() string {
	settings, err := LoadSettings(m.Dir)
	if err != nil {
		return fmt.Sprintf("Previous service settings could not be read (%v). Restart explicitly, for example:\n"+
			"  runfoundry restart -live --no-full-access   (or -live -full-access)", err)
	}
	if settings == nil {
		return ""
	}
	if settings.AuthRequired && os.Getenv(config.EnvAuthToken) == "" {
		return fmt.Sprintf("The running service requires an auth token. Restart it with:\n"+
			"  runfoundry restart -auth-token <token>   (or set %s)", config.EnvAuthToken)
	}
	envCfg := config.Config{}
	if settings.DatabaseFingerprint != "" && config.DatabaseFingerprint(envCfg.EffectiveDatabase()) != settings.DatabaseFingerprint {
		return "The running service uses a different database than the environment default. Restart it with:\n" +
			"  runfoundry restart -db <database-url>"
	}
	return ""
}

// execUpdated runs the newly installed binary directly so the old process
// never launches its own unlinked executable inode.
func (m *Manager) execUpdated(ctx context.Context, exe string, args ...string) int {
	cmd := exec.CommandContext(ctx, exe, args...)
	cmd.Stdout = m.Out
	cmd.Stderr = m.Err
	if err := cmd.Run(); err != nil {
		fmt.Fprintf(m.Err, "error: updated binary finished with %v\n", err)
		return ExitFailed
	}
	return ExitOK
}
