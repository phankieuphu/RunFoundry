//go:build unix

package service

import (
	"bufio"
	"bytes"
	"context"
	"encoding/xml"
	"errors"
	"fmt"
	"io/fs"
	"os"
	"path/filepath"
	"strconv"
	"strings"
)

// launchdThrottleSeconds is the least time between two launches of the job.
const launchdThrottleSeconds = 10

// launchdAdapter manages a per-user LaunchAgent in the GUI domain.
//
// launchd loads every plist in ~/Library/LaunchAgents at login, so the
// definition lives there only when starting at login is on; otherwise it
// lives in the private state directory and is bootstrapped explicitly.
// Stopping boots the job out, so KeepAlive cannot respawn it; it comes
// back on the next explicit start, or at the next login when enabled.
type launchdAdapter struct {
	label      string
	agentsDir  string // ~/Library/LaunchAgents
	privateDir string // <state>/launchd
	uid        int
	tool       string
	runner     CommandRunner
}

func newLaunchdAdapter(label, stateDir string, runner CommandRunner) (*launchdAdapter, error) {
	home, err := os.UserHomeDir()
	if err != nil {
		return nil, err
	}
	return &launchdAdapter{label: label, agentsDir: filepath.Join(home, "Library", "LaunchAgents"),
		privateDir: filepath.Join(stateDir, "launchd"), uid: os.Getuid(), runner: runner}, nil
}

func (a *launchdAdapter) Name() string  { return "launchd" }
func (a *launchdAdapter) Label() string { return a.label }

func (a *launchdAdapter) DefinitionPath(atLogin bool) string {
	if atLogin {
		return filepath.Join(a.agentsDir, a.label+".plist")
	}
	return filepath.Join(a.privateDir, a.label+".plist")
}

func (a *launchdAdapter) DefinitionPaths() []string {
	return []string{a.DefinitionPath(true), a.DefinitionPath(false)}
}

func (a *launchdAdapter) domain() string  { return "gui/" + strconv.Itoa(a.uid) }
func (a *launchdAdapter) service() string { return a.domain() + "/" + a.label }

func (a *launchdAdapter) launchctl(ctx context.Context, args ...string) (string, error) {
	if a.tool == "" {
		tool, err := lookTool("launchctl", "/bin/launchctl")
		if err != nil {
			return "", fmt.Errorf("launchctl was not found. %w", errUnsupported)
		}
		a.tool = tool
	}
	return a.runner.Run(ctx, a.tool, args...)
}

func (a *launchdAdapter) Available(ctx context.Context) error {
	if _, err := a.launchctl(ctx, "print", a.domain()); err != nil {
		return fmt.Errorf("the launchd GUI domain %s is not available (%v).\n"+
			"Install the service from a logged-in macOS desktop session of this user, not over a bare SSH session", a.domain(), err)
	}
	return nil
}

func (a *launchdAdapter) Render(spec NativeSpec) ([]byte, error) {
	if err := spec.validate(); err != nil {
		return nil, err
	}
	var b bytes.Buffer
	str := func(s string) string {
		var e bytes.Buffer
		xml.EscapeText(&e, []byte(s))
		return "<string>" + e.String() + "</string>"
	}
	b.WriteString(`<?xml version="1.0" encoding="UTF-8"?>` + "\n")
	b.WriteString(`<!DOCTYPE plist PUBLIC "-//Apple//DTD PLIST 1.0//EN" "http://www.apple.com/DTDs/PropertyList-1.0.dtd">` + "\n")
	fmt.Fprintf(&b, "<!-- %s. It holds no credentials. -->\n", ownerMarker)
	b.WriteString("<plist version=\"1.0\">\n<dict>\n")
	fmt.Fprintf(&b, "\t<key>Label</key>\n\t%s\n", str(a.label))
	b.WriteString("\t<key>ProgramArguments</key>\n\t<array>\n")
	fmt.Fprintf(&b, "\t\t%s\n", str(spec.Executable))
	for _, arg := range spec.Args {
		fmt.Fprintf(&b, "\t\t%s\n", str(arg))
	}
	b.WriteString("\t</array>\n")
	fmt.Fprintf(&b, "\t<key>WorkingDirectory</key>\n\t%s\n", str(spec.WorkDir))
	b.WriteString("\t<key>EnvironmentVariables</key>\n\t<dict>\n")
	fmt.Fprintf(&b, "\t\t<key>%s</key>\n\t\t%s\n", EnvStateDir, str(spec.StateDir))
	if spec.Path != "" {
		fmt.Fprintf(&b, "\t\t<key>PATH</key>\n\t\t%s\n", str(spec.Path))
	}
	b.WriteString("\t</dict>\n")
	// Start when loaded (at login or an explicit start); relaunch only
	// after an unsuccessful exit, at most every ThrottleInterval seconds.
	b.WriteString("\t<key>RunAtLoad</key>\n\t<true/>\n")
	b.WriteString("\t<key>KeepAlive</key>\n\t<dict>\n\t\t<key>SuccessfulExit</key>\n\t\t<false/>\n\t</dict>\n")
	fmt.Fprintf(&b, "\t<key>ThrottleInterval</key>\n\t<integer>%d</integer>\n", launchdThrottleSeconds)
	fmt.Fprintf(&b, "\t<key>ExitTimeOut</key>\n\t<integer>%d</integer>\n", stopTimeoutSeconds)
	b.WriteString("\t<key>ProcessType</key>\n\t<string>Standard</string>\n")
	b.WriteString("\t<key>Umask</key>\n\t<integer>63</integer>\n")
	b.WriteString("\t<key>StandardOutPath</key>\n\t<string>/dev/null</string>\n")
	fmt.Fprintf(&b, "\t<key>StandardErrorPath</key>\n\t%s\n", str(spec.crashLog()))
	b.WriteString("</dict>\n</plist>\n")
	return b.Bytes(), nil
}

// loaded reports whether the job is loaded, with its state and PID.
func (a *launchdAdapter) loaded(ctx context.Context) (bool, string, int, error) {
	out, err := a.launchctl(ctx, "print", a.service())
	if err != nil {
		// 113: "Could not find service" in the domain.
		if code := exitCode(err); code == 113 || code == 3 || strings.Contains(out, "Could not find service") {
			return false, "", 0, nil
		}
		return false, "", 0, err
	}
	state, pid := "", 0
	scanner := bufio.NewScanner(strings.NewReader(out))
	for scanner.Scan() {
		key, value, ok := strings.Cut(strings.TrimSpace(scanner.Text()), " = ")
		if !ok {
			continue
		}
		switch key {
		case "state":
			if state == "" {
				state = value
			}
		case "pid":
			if pid == 0 {
				pid, _ = strconv.Atoi(value)
			}
		}
	}
	return true, state, pid, nil
}

func (a *launchdAdapter) Inspect(ctx context.Context) (NativeState, error) {
	var state NativeState
	for _, atLogin := range []bool{true, false} {
		data, err := os.ReadFile(a.DefinitionPath(atLogin))
		if err == nil && ownedDefinition(data) {
			state.Registered = true
			state.AtLogin = state.AtLogin || atLogin
		}
	}
	loaded, detail, pid, err := a.loaded(ctx)
	if err != nil {
		return state, err
	}
	state.Detail = "not loaded"
	if loaded {
		state.Detail = detail
		state.PID = pid
		// A loaded job with KeepAlive is running or waiting to relaunch.
		state.Active = detail != "" && detail != "not running" || pid > 0
	}
	return state, nil
}

func (a *launchdAdapter) bootout(ctx context.Context) error {
	loaded, _, _, err := a.loaded(ctx)
	if err != nil || !loaded {
		return err
	}
	_, err = a.launchctl(ctx, "bootout", a.service())
	return err
}

// Install writes the definition for spec.AtLogin, removes the other one,
// and (re)loads the job, which starts it.
func (a *launchdAdapter) Install(ctx context.Context, spec NativeSpec, definition []byte) error {
	if err := checkForeign(a.DefinitionPaths()); err != nil {
		return err
	}
	if err := ensurePrivateDir(a.privateDir); err != nil {
		return err
	}
	path := a.DefinitionPath(spec.AtLogin)
	if err := writeDefinition(path, definition); err != nil {
		return err
	}
	if err := removeOwned(a.DefinitionPath(!spec.AtLogin)); err != nil {
		return err
	}
	if err := a.bootout(ctx); err != nil {
		return err
	}
	_, err := a.launchctl(ctx, "bootstrap", a.domain(), path)
	return err
}

// SetLogin moves the definition in or out of LaunchAgents. The loaded job
// keeps running or stays stopped: nothing is bootstrapped here, so
// RunAtLoad cannot start it as a side effect.
func (a *launchdAdapter) SetLogin(_ context.Context, spec NativeSpec, definition []byte, atLogin bool) error {
	if err := checkForeign(a.DefinitionPaths()); err != nil {
		return err
	}
	if err := ensurePrivateDir(a.privateDir); err != nil {
		return err
	}
	if err := writeDefinition(a.DefinitionPath(atLogin), definition); err != nil {
		return err
	}
	return removeOwned(a.DefinitionPath(!atLogin))
}

func (a *launchdAdapter) Start(ctx context.Context, spec NativeSpec) error {
	loaded, _, _, err := a.loaded(ctx)
	if err != nil {
		return err
	}
	if !loaded {
		path := a.DefinitionPath(spec.AtLogin)
		if _, err := os.Stat(path); err != nil {
			return fmt.Errorf("the LaunchAgent definition %s is missing; run runfoundry service install", path)
		}
		_, err = a.launchctl(ctx, "bootstrap", a.domain(), path)
		return err
	}
	_, err = a.launchctl(ctx, "kickstart", a.service())
	return err
}

func (a *launchdAdapter) Stop(ctx context.Context) error { return a.bootout(ctx) }

func (a *launchdAdapter) Uninstall(ctx context.Context) error {
	if err := checkForeign(a.DefinitionPaths()); err != nil {
		return err
	}
	if err := a.bootout(ctx); err != nil {
		return err
	}
	for _, path := range a.DefinitionPaths() {
		if err := removeOwned(path); err != nil && !errors.Is(err, fs.ErrNotExist) {
			return err
		}
	}
	return nil
}
