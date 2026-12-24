//go:build unix

package service

import (
	"bufio"
	"context"
	"fmt"
	"os"
	"path/filepath"
	"strconv"
	"strings"
)

// Recovery limits of the native managers. The worker's own failure count
// (recovery.go) is the final bound on both systems.
const (
	restartDelaySeconds   = 5
	startLimitBurst       = 5
	startLimitIntervalSec = 600
	// stopTimeoutSeconds is how long the manager lets the worker shut down
	// gracefully before it kills it.
	stopTimeoutSeconds = 45
)

// systemdAdapter manages a systemd user unit. It never touches system
// units or lingering.
type systemdAdapter struct {
	unit    string // runfoundry.service
	unitDir string // ~/.config/systemd/user
	tool    string // absolute path of systemctl, resolved by Available
	runner  CommandRunner
}

// newSystemdAdapter manages unit (without .service) under the user's
// systemd configuration directory.
func newSystemdAdapter(unit string, runner CommandRunner) (*systemdAdapter, error) {
	dir := os.Getenv("XDG_CONFIG_HOME")
	if dir == "" || !filepath.IsAbs(dir) {
		home, err := os.UserHomeDir()
		if err != nil {
			return nil, err
		}
		dir = filepath.Join(home, ".config")
	}
	return &systemdAdapter{unit: unit + ".service", unitDir: filepath.Join(dir, "systemd", "user"), runner: runner}, nil
}

func (a *systemdAdapter) Name() string  { return "systemd" }
func (a *systemdAdapter) Label() string { return a.unit }

func (a *systemdAdapter) DefinitionPath(bool) string { return filepath.Join(a.unitDir, a.unit) }

func (a *systemdAdapter) DefinitionPaths() []string { return []string{a.DefinitionPath(false)} }

func (a *systemdAdapter) systemctl(ctx context.Context, args ...string) (string, error) {
	if a.tool == "" {
		if err := a.Available(ctx); err != nil {
			return "", err
		}
	}
	return a.runner.Run(ctx, a.tool, append([]string{"--user"}, args...)...)
}

func (a *systemdAdapter) Available(ctx context.Context) error {
	if a.tool == "" {
		tool, err := lookTool("systemctl", "/usr/bin/systemctl", "/bin/systemctl")
		if err != nil {
			return fmt.Errorf("systemctl was not found, so systemd user services are unavailable here. %w", errUnsupported)
		}
		a.tool = tool
	}
	if _, err := a.runner.Run(ctx, a.tool, "--user", "show", "--property=Version"); err != nil {
		return fmt.Errorf("the systemd user manager does not answer (%v).\n"+
			"Run this from a login session of the user (not su or a bare SSH command without a session),\n"+
			"or check that XDG_RUNTIME_DIR and DBUS_SESSION_BUS_ADDRESS are set", err)
	}
	return nil
}

// Render writes a user unit. Values are quoted for systemd: % specifiers
// are doubled everywhere and $ in ExecStart, so no path can expand.
func (a *systemdAdapter) Render(spec NativeSpec) ([]byte, error) {
	if err := spec.validate(); err != nil {
		return nil, err
	}
	exec := []string{systemdExecQuote(spec.Executable)}
	for _, arg := range spec.Args {
		exec = append(exec, systemdExecQuote(arg))
	}
	var b strings.Builder
	fmt.Fprintf(&b, "# %s.\n# Change it with runfoundry service install; remove it with runfoundry service uninstall.\n", ownerMarker)
	b.WriteString("# It holds no credentials: they stay in managed-secrets.json in the state directory.\n")
	b.WriteString("[Unit]\nDescription=RunFoundry workflow runner\n")
	fmt.Fprintf(&b, "StartLimitIntervalSec=%d\nStartLimitBurst=%d\n\n", startLimitIntervalSec, startLimitBurst)
	b.WriteString("[Service]\nType=simple\n")
	fmt.Fprintf(&b, "ExecStart=%s\n", strings.Join(exec, " "))
	fmt.Fprintf(&b, "WorkingDirectory=%s\n", systemdPathEscape(spec.WorkDir))
	fmt.Fprintf(&b, "Environment=%s\n", systemdEnvQuote(EnvStateDir+"="+spec.StateDir))
	if spec.Path != "" {
		fmt.Fprintf(&b, "Environment=%s\n", systemdEnvQuote("PATH="+spec.Path))
	}
	// Recover only from failures: a clean exit (intentional stop, or the
	// worker giving up after repeated failures) stays down.
	fmt.Fprintf(&b, "Restart=on-failure\nRestartSec=%d\n", restartDelaySeconds)
	fmt.Fprintf(&b, "TimeoutStopSec=%d\nKillMode=mixed\nKillSignal=SIGTERM\n", stopTimeoutSeconds)
	// The worker logs to its own redacting log; sign-in links and raw
	// output never reach the journal.
	b.WriteString("StandardInput=null\nStandardOutput=null\n")
	fmt.Fprintf(&b, "StandardError=append:%s\n", systemdPathEscape(spec.crashLog()))
	b.WriteString("UMask=0077\nNoNewPrivileges=yes\n\n")
	b.WriteString("[Install]\nWantedBy=default.target\n")
	return []byte(b.String()), nil
}

// systemdExecQuote quotes one ExecStart word.
func systemdExecQuote(s string) string {
	r := strings.NewReplacer(`\`, `\\`, `"`, `\"`, "%", "%%", "$", "$$")
	return `"` + r.Replace(s) + `"`
}

// systemdEnvQuote quotes one Environment assignment.
func systemdEnvQuote(s string) string {
	r := strings.NewReplacer(`\`, `\\`, `"`, `\"`, "%", "%%")
	return `"` + r.Replace(s) + `"`
}

// systemdPathEscape escapes specifiers in a path setting.
func systemdPathEscape(s string) string { return strings.ReplaceAll(s, "%", "%%") }

func (a *systemdAdapter) Inspect(ctx context.Context) (NativeState, error) {
	out, err := a.systemctl(ctx, "show", a.unit, "--no-pager",
		"--property=LoadState,ActiveState,SubState,UnitFileState,MainPID")
	if err != nil {
		return NativeState{}, err
	}
	props := map[string]string{}
	scanner := bufio.NewScanner(strings.NewReader(out))
	for scanner.Scan() {
		if key, value, ok := strings.Cut(scanner.Text(), "="); ok {
			props[key] = strings.TrimSpace(value)
		}
	}
	state := NativeState{Detail: props["ActiveState"]}
	if sub := props["SubState"]; sub != "" && sub != state.Detail {
		state.Detail += " (" + sub + ")"
	}
	load := props["LoadState"]
	state.Registered = load != "" && load != "not-found"
	if _, err := os.Stat(a.DefinitionPath(false)); err != nil {
		state.Registered = false
	}
	switch props["ActiveState"] {
	case "active", "activating", "reloading", "deactivating":
		state.Active = true
	}
	// A unit waiting to restart after a crash is still managed.
	if props["SubState"] == "auto-restart" {
		state.Active = true
	}
	state.AtLogin = strings.HasPrefix(props["UnitFileState"], "enabled")
	state.PID, _ = strconv.Atoi(props["MainPID"])
	return state, nil
}

func (a *systemdAdapter) Install(ctx context.Context, spec NativeSpec, definition []byte) error {
	if err := checkForeign(a.DefinitionPaths()); err != nil {
		return err
	}
	if err := writeDefinition(a.DefinitionPath(false), definition); err != nil {
		return err
	}
	_, err := a.systemctl(ctx, "daemon-reload")
	return err
}

func (a *systemdAdapter) SetLogin(ctx context.Context, _ NativeSpec, _ []byte, atLogin bool) error {
	action := "disable"
	if atLogin {
		action = "enable"
	}
	_, err := a.systemctl(ctx, action, a.unit)
	return err
}

func (a *systemdAdapter) Start(ctx context.Context, _ NativeSpec) error {
	// An explicit start clears a start-rate limit hit by earlier failures.
	a.systemctl(ctx, "reset-failed", a.unit)
	_, err := a.systemctl(ctx, "start", a.unit)
	return err
}

func (a *systemdAdapter) Stop(ctx context.Context) error {
	_, err := a.systemctl(ctx, "stop", a.unit)
	return err
}

func (a *systemdAdapter) Uninstall(ctx context.Context) error {
	if err := checkForeign(a.DefinitionPaths()); err != nil {
		return err
	}
	a.systemctl(ctx, "disable", a.unit)
	if err := removeOwned(a.DefinitionPath(false)); err != nil {
		return err
	}
	if _, err := a.systemctl(ctx, "daemon-reload"); err != nil {
		return err
	}
	a.systemctl(ctx, "reset-failed", a.unit)
	return nil
}
