//go:build unix

package service

import (
	"bytes"
	"context"
	"errors"
	"fmt"
	"io/fs"
	"os"
	"os/exec"
	"path/filepath"
	"strings"
	"time"
	"unicode"
)

// NativeSpec is what a native service manager needs to run the managed
// worker. It holds no secrets: credentials stay in managed-secrets.json.
type NativeSpec struct {
	// Executable is the absolute path of the runfoundry binary; Args
	// follow it (service run).
	Executable string   `json:"executable"`
	Args       []string `json:"args"`
	// WorkDir is the absolute working directory of the worker.
	WorkDir string `json:"workDir"`
	// StateDir is the absolute state directory, passed as
	// RUNFOUNDRY_STATE_DIR so the worker never depends on login variables.
	StateDir string `json:"stateDir"`
	// Path is the PATH the worker resolves provider CLIs with.
	Path string `json:"path"`
	// AtLogin starts the worker when the user logs in.
	AtLogin bool `json:"atLogin"`
}

// crashLog is where the native manager sends what the worker writes
// outside its redacting log (a Go panic); never to the system journal.
func (s NativeSpec) crashLog() string { return filepath.Join(s.StateDir, logsDir, crashFile) }

// validate refuses values that a unit file or plist cannot hold safely.
func (s NativeSpec) validate() error {
	for name, value := range map[string]string{"executable": s.Executable, "working directory": s.WorkDir, "state directory": s.StateDir} {
		if value == "" || !filepath.IsAbs(value) {
			return fmt.Errorf("the %s must be an absolute path, got %q", name, value)
		}
	}
	values := append([]string{s.Executable, s.WorkDir, s.StateDir, s.Path}, s.Args...)
	for _, value := range values {
		for _, r := range value {
			if unicode.IsControl(r) {
				return fmt.Errorf("%q contains a control character, which a service definition cannot hold", value)
			}
		}
	}
	return nil
}

// NativeState is what the native manager reports about the registration.
type NativeState struct {
	// Registered means a definition is installed and known to the manager.
	Registered bool
	// Active means the manager runs (or is starting) the worker process.
	Active bool
	// AtLogin means the worker starts at the next login.
	AtLogin bool
	// PID is the worker's process ID, when known.
	PID int
	// Detail is the manager's own state word, for status.
	Detail string
}

// NativeAdapter drives one native service manager for the current user.
// Implementations never need root and never signal a stored PID.
type NativeAdapter interface {
	// Name is "systemd" or "launchd".
	Name() string
	// Label is the unit or job label.
	Label() string
	// DefinitionPaths lists every path a definition of this label may be
	// installed at, so foreign files there are never overwritten.
	DefinitionPaths() []string
	// DefinitionPath is where a definition with the login policy lives.
	DefinitionPath(atLogin bool) string
	// Available fails with setup advice when the manager cannot be used.
	Available(ctx context.Context) error
	// Render returns the definition for spec, marked as owned.
	Render(spec NativeSpec) ([]byte, error)
	// Inspect reports the registration and the job state.
	Inspect(ctx context.Context) (NativeState, error)
	// Install writes definition atomically and makes the manager load it.
	// launchd starts the job on load; the caller stops it when needed.
	Install(ctx context.Context, spec NativeSpec, definition []byte) error
	// SetLogin turns starting at login on or off without starting or
	// stopping the job.
	SetLogin(ctx context.Context, spec NativeSpec, definition []byte, atLogin bool) error
	// Start starts the job now; Stop stops it so it stays stopped.
	Start(ctx context.Context, spec NativeSpec) error
	Stop(ctx context.Context) error
	// Uninstall removes the definitions and unloads the job.
	Uninstall(ctx context.Context) error
}

// ownerMarker marks a definition RunFoundry wrote; files without it are
// never overwritten or removed.
const ownerMarker = "Managed by RunFoundry (runfoundry service install)"

// ownedDefinition reports whether data was written by RunFoundry.
func ownedDefinition(data []byte) bool { return bytes.Contains(data, []byte(ownerMarker)) }

// checkForeign fails when a definition RunFoundry did not write occupies
// one of paths.
func checkForeign(paths []string) error {
	for _, path := range paths {
		info, err := os.Lstat(path)
		if errors.Is(err, fs.ErrNotExist) {
			continue
		}
		if err != nil {
			return err
		}
		if !info.Mode().IsRegular() {
			return fmt.Errorf("%s exists and is not a regular file; RunFoundry will not replace it", path)
		}
		data, err := os.ReadFile(path)
		if err != nil {
			return err
		}
		if !ownedDefinition(data) {
			return fmt.Errorf("%s exists and was not written by RunFoundry; RunFoundry will not overwrite or remove it", path)
		}
	}
	return nil
}

// writeDefinition replaces path atomically with data (0600), creating its
// directory (0700) when missing.
func writeDefinition(path string, data []byte) error {
	if err := os.MkdirAll(filepath.Dir(path), 0o700); err != nil {
		return err
	}
	tmp, err := os.CreateTemp(filepath.Dir(path), "."+filepath.Base(path)+".*")
	if err != nil {
		return err
	}
	defer os.Remove(tmp.Name())
	if err := tmp.Chmod(0o600); err != nil {
		tmp.Close()
		return err
	}
	if _, err := tmp.Write(data); err != nil {
		tmp.Close()
		return err
	}
	if err := tmp.Close(); err != nil {
		return err
	}
	return os.Rename(tmp.Name(), path)
}

// removeOwned deletes path when it holds a RunFoundry definition.
func removeOwned(path string) error {
	data, err := os.ReadFile(path)
	if errors.Is(err, fs.ErrNotExist) {
		return nil
	}
	if err != nil {
		return err
	}
	if !ownedDefinition(data) {
		return fmt.Errorf("%s was not written by RunFoundry; not removing it", path)
	}
	return os.Remove(path)
}

// CommandRunner runs a native manager command with an argument array
// (never a shell). It returns the combined output.
type CommandRunner interface {
	Run(ctx context.Context, name string, args ...string) (string, error)
}

// CommandError is a failed native manager command. Its message is bounded
// and redacted.
type CommandError struct {
	Command  string
	ExitCode int
	Output   string
	Err      error
}

func (e *CommandError) Error() string {
	message := fmt.Sprintf("%s failed", e.Command)
	if e.ExitCode > 0 {
		message += fmt.Sprintf(" (exit status %d)", e.ExitCode)
	} else if e.Err != nil {
		message += ": " + Redact(e.Err.Error())
	}
	if out := strings.TrimSpace(e.Output); out != "" {
		message += ": " + out
	}
	return message
}

func (e *CommandError) Unwrap() error { return e.Err }

// exitCode returns the exit status of a failed command, or -1.
func exitCode(err error) int {
	var commandErr *CommandError
	if errors.As(err, &commandErr) {
		return commandErr.ExitCode
	}
	return -1
}

// maxCommandOutput bounds what a command error carries.
const maxCommandOutput = 2000

// execRunner runs commands with a deadline.
type execRunner struct{ timeout time.Duration }

func (r execRunner) Run(ctx context.Context, name string, args ...string) (string, error) {
	timeout := r.timeout
	if timeout <= 0 {
		timeout = time.Minute
	}
	ctx, cancel := context.WithTimeout(ctx, timeout)
	defer cancel()
	cmd := exec.CommandContext(ctx, name, args...)
	cmd.Stdin = nil
	var output limitedBuffer
	cmd.Stdout, cmd.Stderr = &output, &output
	err := cmd.Run()
	text := output.String()
	if err == nil {
		return text, nil
	}
	short := Redact(text)
	if len(short) > maxCommandOutput {
		short = short[:maxCommandOutput] + "…"
	}
	command := Redact(filepath.Base(name) + " " + strings.Join(args, " "))
	if len(command) > 200 {
		command = command[:200] + "…"
	}
	commandErr := &CommandError{Command: command, Output: short, Err: err}
	var exitErr *exec.ExitError
	if errors.As(err, &exitErr) {
		commandErr.ExitCode = exitErr.ExitCode()
	}
	if ctx.Err() != nil {
		commandErr.Err = fmt.Errorf("timed out after %s", timeout)
		commandErr.ExitCode = 0
	}
	return text, commandErr
}

// limitedBuffer keeps at most 64 KiB of output.
type limitedBuffer struct{ buf bytes.Buffer }

func (b *limitedBuffer) Write(p []byte) (int, error) {
	if room := 64<<10 - b.buf.Len(); room > 0 {
		if len(p) > room {
			b.buf.Write(p[:room])
		} else {
			b.buf.Write(p)
		}
	}
	return len(p), nil
}

func (b *limitedBuffer) String() string { return b.buf.String() }

// lookTool finds a manager tool at its usual absolute locations first, then
// in PATH, so a login session's PATH cannot substitute another binary.
func lookTool(name string, candidates ...string) (string, error) {
	for _, candidate := range candidates {
		if info, err := os.Stat(candidate); err == nil && info.Mode().IsRegular() && info.Mode().Perm()&0o111 != 0 {
			return candidate, nil
		}
	}
	path, err := exec.LookPath(name)
	if err != nil {
		return "", err
	}
	return filepath.Abs(path)
}

// errUnsupported means this system has no supported native manager.
var errUnsupported = errors.New("native service management needs systemd (Linux) or launchd (macOS); " +
	"use runfoundry start, which runs RunFoundry as a detached background process")

// unsupportedAdapter is the adapter of systems without systemd or launchd.
type unsupportedAdapter struct{}

func (unsupportedAdapter) Name() string                            { return "none" }
func (unsupportedAdapter) Label() string                           { return "" }
func (unsupportedAdapter) DefinitionPaths() []string               { return nil }
func (unsupportedAdapter) DefinitionPath(bool) string              { return "" }
func (unsupportedAdapter) Available(context.Context) error         { return errUnsupported }
func (unsupportedAdapter) Render(NativeSpec) ([]byte, error)       { return nil, errUnsupported }
func (unsupportedAdapter) Stop(context.Context) error              { return errUnsupported }
func (unsupportedAdapter) Uninstall(context.Context) error         { return errUnsupported }
func (unsupportedAdapter) Start(context.Context, NativeSpec) error { return errUnsupported }
func (unsupportedAdapter) Inspect(context.Context) (NativeState, error) {
	return NativeState{}, errUnsupported
}
func (unsupportedAdapter) Install(context.Context, NativeSpec, []byte) error { return errUnsupported }
func (unsupportedAdapter) SetLogin(context.Context, NativeSpec, []byte, bool) error {
	return errUnsupported
}
