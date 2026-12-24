// Package service runs RunFoundry as a detached background service for the
// current OS user and manages it: start, stop, restart, status and logs.
//
// An exclusive lock on service.lock in the private state directory decides
// which process is the running instance; service.json only describes it.
// The CLI talks to the instance over an owner-only Unix control socket,
// authenticated with a per-instance secret, and never signals a process
// found through a PID.
package service

import (
	"context"
	"crypto/rand"
	"encoding/hex"
	"encoding/json"
	"errors"
	"fmt"
	"io"
	"io/fs"
	"os"
	"path/filepath"
	"runtime"
	"time"

	"runfoundry/config"
)

// RunFunc serves RunFoundry with cfg until ctx ends (application.Run).
type RunFunc func(ctx context.Context, cfg config.Config, stdin io.Reader, stdout io.Writer) error

// EnvStateDir overrides the state directory, for tests and separate profiles.
const EnvStateDir = "RUNFOUNDRY_STATE_DIR"

// File names inside the state directory.
const (
	lockFile     = "service.lock"
	lifecycleLck = "lifecycle.lock"
	metadataFile = "service.json"
	settingsFile = "service-config.json"
	socketFile   = "control.sock"
	secretFile   = "control.secret"
	logsDir      = "logs"
	logFile      = "runfoundry.log"
	crashFile    = "crash.log"
)

// Service states reported by status.
const (
	StateStarting  = "starting"
	StateRunning   = "running"
	StateStopping  = "stopping"
	StateStopped   = "stopped"
	StateUnhealthy = "unhealthy"
	StateUnknown   = "unknown"
	// StateAbsent means no native service is installed.
	StateAbsent = "absent"
)

// Metadata describes the running instance. It never holds secrets: no
// database URL, token, credential or environment.
type Metadata struct {
	PID        int       `json:"pid"`
	InstanceID string    `json:"instanceId"`
	StartedAt  time.Time `json:"startedAt"`
	Address    string    `json:"address"`
	Live       bool      `json:"live"`
	FullAccess bool      `json:"fullAccess"`
	State      string    `json:"state"`
}

// URL is the web address of the instance.
func (m Metadata) URL() string {
	if m.Address == "" {
		return ""
	}
	return "http://" + m.Address
}

// StateDir returns the private per-user state directory: $RUNFOUNDRY_STATE_DIR,
// ~/Library/Application Support/RunFoundry on macOS, otherwise
// $XDG_STATE_HOME/runfoundry or ~/.local/state/runfoundry.
func StateDir() (string, error) {
	if dir := os.Getenv(EnvStateDir); dir != "" {
		return filepath.Abs(dir)
	}
	home, err := os.UserHomeDir()
	if err != nil {
		return "", err
	}
	if runtime.GOOS == "darwin" {
		return filepath.Join(home, "Library", "Application Support", "RunFoundry"), nil
	}
	if xdg := os.Getenv("XDG_STATE_HOME"); xdg != "" && filepath.IsAbs(xdg) {
		return filepath.Join(xdg, "runfoundry"), nil
	}
	return filepath.Join(home, ".local", "state", "runfoundry"), nil
}

// ensurePrivateDir creates dir with mode 0700 and refuses one that belongs
// to another user or that others can access.
func ensurePrivateDir(dir string) error {
	if err := os.MkdirAll(dir, 0o700); err != nil {
		return err
	}
	info, err := os.Lstat(dir)
	if err != nil {
		return err
	}
	if !info.IsDir() {
		return fmt.Errorf("%s is not a directory", dir)
	}
	if err := checkOwner(dir, info); err != nil {
		return err
	}
	if info.Mode().Perm() != 0o700 {
		return os.Chmod(dir, 0o700)
	}
	return nil
}

// writePrivateJSON replaces path atomically with value, readable only by
// the owner.
func writePrivateJSON(path string, value any) error {
	data, err := json.MarshalIndent(value, "", "  ")
	if err != nil {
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
	if _, err := tmp.Write(append(data, '\n')); err != nil {
		tmp.Close()
		return err
	}
	if err := tmp.Close(); err != nil {
		return err
	}
	return os.Rename(tmp.Name(), path)
}

func readJSON(path string, value any) error {
	data, err := os.ReadFile(path)
	if err != nil {
		return err
	}
	return json.Unmarshal(data, value)
}

// readMetadata returns nil when there is no metadata.
func readMetadata(dir string) (*Metadata, error) {
	var meta Metadata
	if err := readJSON(filepath.Join(dir, metadataFile), &meta); err != nil {
		if errors.Is(err, fs.ErrNotExist) {
			return nil, nil
		}
		return nil, err
	}
	return &meta, nil
}

func writeMetadata(dir string, meta Metadata) error {
	return writePrivateJSON(filepath.Join(dir, metadataFile), meta)
}

// LoadSettings returns the settings the background service was last
// started with, or nil when there are none.
func LoadSettings(dir string) (*config.ServiceSettings, error) {
	var settings config.ServiceSettings
	if err := readJSON(filepath.Join(dir, settingsFile), &settings); err != nil {
		if errors.Is(err, fs.ErrNotExist) {
			return nil, nil
		}
		return nil, fmt.Errorf("read %s: %w", settingsFile, err)
	}
	return &settings, nil
}

func saveSettings(dir string, settings config.ServiceSettings) error {
	return writePrivateJSON(filepath.Join(dir, settingsFile), settings)
}

// removeInstanceFiles deletes what a stopped instance leaves behind. The
// caller must hold or have checked the service lock.
func removeInstanceFiles(dir string) {
	for _, name := range []string{metadataFile, socketFile, secretFile} {
		os.Remove(filepath.Join(dir, name))
	}
}

func randomID() (string, error) {
	var b [16]byte
	if _, err := rand.Read(b[:]); err != nil {
		return "", err
	}
	return hex.EncodeToString(b[:]), nil
}
