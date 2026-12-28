//go:build !unix

package service

import (
	"context"
	"fmt"
	"io"
	"os"

	"runfoundry/config"
	"runfoundry/internal/adapters/updater"
)

// Exit codes of the lifecycle commands.
const (
	ExitOK      = 0
	ExitFailed  = 1
	ExitUsage   = 2
	ExitStopped = 3
)

// IsChild is always false: the background service needs Linux or macOS.
func IsChild() bool { return false }

// RunChild is not supported on this system.
func RunChild(RunFunc) int { return ExitFailed }

func checkOwner(string, os.FileInfo) error { return nil }

// Manager runs the lifecycle commands. On this system only
// start --foreground is supported.
type Manager struct {
	Dir string
	Out io.Writer
	Err io.Writer
}

// NewManager manages the profile in StateDir().
func NewManager(out, errOut io.Writer) (*Manager, error) {
	dir, err := StateDir()
	if err != nil {
		return nil, err
	}
	return &Manager{Dir: dir, Out: out, Err: errOut}, nil
}

// Run serves in the foreground for start --foreground and refuses the
// other lifecycle commands.
func (m *Manager) Run(ctx context.Context, cfg config.Config, run RunFunc) int {
	if cfg.Command == config.CommandOpen {
		url := cfg.URL
		if url == "" {
			url = DefaultURL
		}
		return openSignIn(m.Out, m.Err, url, false)
	}
	if cfg.Command == config.CommandUpdate {
		if _, err := updater.Run(ctx, updater.Options{
			CurrentVersion: config.Version,
			TargetVersion:  cfg.UpdateVersion,
			CheckOnly:      cfg.UpdateCheck,
			Force:          cfg.UpdateForce,
			Out:            m.Out,
			Err:            m.Err,
		}); err != nil {
			fmt.Fprintf(m.Err, "error: %v\n", err)
			return ExitFailed
		}
		return ExitOK
	}
	if cfg.Command == config.CommandStart && cfg.Foreground {
		if err := run(ctx, cfg, os.Stdin, m.Out); err != nil {
			fmt.Fprintln(m.Err, err)
			return ExitFailed
		}
		return ExitOK
	}
	fmt.Fprintln(m.Err, "the RunFoundry background service needs Linux or macOS; use runfoundry start --foreground")
	return ExitUsage
}
