//go:build unix

package service

import (
	"bytes"
	"encoding/json"
	"errors"
	"fmt"
	"io"
	"io/fs"
	"os"
	"path/filepath"
	"syscall"
	"time"

	"runfoundry/config"
)

// Files of the native service in the state directory.
const (
	registrationFile = "native-service.json"
	secretsFile      = config.ManagedSecretsFile
	recoveryFile     = "recovery.json"
	operationFile    = "native-operation.json"
)

// registrationSchema is the version of native-service.json.
const registrationSchema = 1

// Registration is the non-secret record of the native service RunFoundry
// installed for this user (native-service.json).
type Registration struct {
	SchemaVersion  int        `json:"schemaVersion"`
	Manager        string     `json:"manager"`
	Label          string     `json:"label"`
	DefinitionPath string     `json:"definitionPath"`
	AtLogin        bool       `json:"atLogin"`
	Live           bool       `json:"live"`
	FullAccess     bool       `json:"fullAccess"`
	Spec           NativeSpec `json:"spec"`
	InstalledAt    time.Time  `json:"installedAt"`
	UpdatedAt      time.Time  `json:"updatedAt"`
}

// loadRegistration returns nil when RunFoundry has no native registration.
func loadRegistration(dir string) (*Registration, error) {
	var reg Registration
	if err := readPrivateJSON(filepath.Join(dir, registrationFile), &reg, false); err != nil {
		if errors.Is(err, fs.ErrNotExist) {
			return nil, nil
		}
		return nil, fmt.Errorf("read %s: %w", registrationFile, err)
	}
	if reg.SchemaVersion != registrationSchema {
		return nil, fmt.Errorf("%s has unsupported schema version %d", registrationFile, reg.SchemaVersion)
	}
	if reg.Manager == "" || reg.Label == "" {
		return nil, fmt.Errorf("%s is incomplete", registrationFile)
	}
	return &reg, nil
}

func saveRegistration(dir string, reg Registration) error {
	reg.SchemaVersion = registrationSchema
	return writePrivateJSON(filepath.Join(dir, registrationFile), reg)
}

// ManagedSecrets are the credentials of the natively managed service. The
// user provisions them in managed-secrets.json (owner-only, 0600); RunFoundry
// never writes this file and never copies ambient environment secrets.
type ManagedSecrets struct {
	SchemaVersion        int    `json:"schemaVersion"`
	AuthToken            string `json:"authToken,omitempty"`
	DatabaseURL          string `json:"databaseUrl,omitempty"`
	SignalURL            string `json:"signalUrl,omitempty"`
	SignalAccount        string `json:"signalAccount,omitempty"`
	SignalAttachmentsDir string `json:"signalAttachmentsDir,omitempty"`
}

// noFollow makes opening a private file fail on a symlink swapped in
// after the Lstat check.
const noFollow = syscall.O_NOFOLLOW

// maxPrivateFile bounds the private JSON files RunFoundry reads.
const maxPrivateFile = 64 << 10

// loadManagedSecrets reads managed-secrets.json. A missing file means no
// credentials. It refuses symlinks, files of another user and files that
// group or others can access.
func loadManagedSecrets(dir string) (ManagedSecrets, error) {
	var secrets ManagedSecrets
	err := readPrivateJSON(filepath.Join(dir, secretsFile), &secrets, true)
	if errors.Is(err, fs.ErrNotExist) {
		return ManagedSecrets{SchemaVersion: 1}, nil
	}
	if err != nil {
		return ManagedSecrets{}, fmt.Errorf("%s: %w", secretsFile, err)
	}
	if secrets.SchemaVersion != 1 {
		return ManagedSecrets{}, fmt.Errorf("%s: schemaVersion must be 1", secretsFile)
	}
	return secrets, nil
}

// readPrivateJSON decodes path, refusing symlinks, non-regular files, files
// of another user, files others can access and oversized files. strict
// also refuses unknown fields.
func readPrivateJSON(path string, value any, strict bool) error {
	info, err := os.Lstat(path)
	if err != nil {
		return err
	}
	if info.Mode()&fs.ModeSymlink != 0 {
		return errors.New("is a symbolic link; RunFoundry only reads a regular file here")
	}
	if !info.Mode().IsRegular() {
		return errors.New("is not a regular file")
	}
	if err := checkOwner(path, info); err != nil {
		return err
	}
	if info.Mode().Perm()&0o077 != 0 {
		return fmt.Errorf("is accessible by other users (mode %04o); run chmod 600 %s", info.Mode().Perm(), path)
	}
	file, err := os.OpenFile(path, os.O_RDONLY|noFollow, 0)
	if err != nil {
		return err
	}
	defer file.Close()
	data, err := io.ReadAll(io.LimitReader(file, maxPrivateFile+1))
	if err != nil {
		return err
	}
	if len(data) > maxPrivateFile {
		return errors.New("is too large")
	}
	decoder := json.NewDecoder(bytes.NewReader(data))
	if strict {
		decoder.DisallowUnknownFields()
	}
	if err := decoder.Decode(value); err != nil {
		// Never echo the content: it may hold a credential.
		return errors.New("is not valid JSON of the expected form")
	}
	return nil
}

// recoveryState bounds automatic recovery (recovery.json). The worker
// counts consecutive failures; after maxFailures it stops recovering and
// exits successfully, so neither systemd nor launchd respawns it.
type recoveryState struct {
	// Running is set while a worker runs; a set flag at the next start
	// means the previous worker died without cleaning up.
	Running bool `json:"running"`
	// Failures counts consecutive failed or short-lived runs.
	Failures int `json:"failures"`
	// Suspended stops automatic recovery until an explicit start.
	Suspended bool   `json:"suspended"`
	Reason    string `json:"reason,omitempty"`
	// LastStart and LastFailure are informational.
	LastStart   time.Time `json:"lastStart,omitzero"`
	LastFailure time.Time `json:"lastFailure,omitzero"`
}

// Recovery bounds.
const (
	// maxFailures consecutive failures suspend automatic recovery.
	maxFailures = 5
	// healthyAfter of readiness resets the failure count.
	healthyAfter = time.Minute
)

func loadRecovery(dir string) recoveryState {
	var state recoveryState
	if err := readPrivateJSON(filepath.Join(dir, recoveryFile), &state, false); err != nil {
		return recoveryState{}
	}
	return state
}

func saveRecovery(dir string, state recoveryState) error {
	return writePrivateJSON(filepath.Join(dir, recoveryFile), state)
}

// resetRecovery clears the failure count and a suspension, for an explicit
// start or install.
func resetRecovery(dir string) error { return saveRecovery(dir, recoveryState{}) }

// operationMarker records a native mutation in progress. A marker left
// behind means it was interrupted; install or uninstall repairs it.
type operationMarker struct {
	Operation string    `json:"operation"`
	PID       int       `json:"pid"`
	StartedAt time.Time `json:"startedAt"`
}

func beginOperation(dir, operation string) error {
	return writePrivateJSON(filepath.Join(dir, operationFile),
		operationMarker{Operation: operation, PID: os.Getpid(), StartedAt: time.Now().UTC().Truncate(time.Second)})
}

func endOperation(dir string) { os.Remove(filepath.Join(dir, operationFile)) }

// interruptedOperation returns the marker of an interrupted mutation. The
// caller holds the lifecycle lock, so no mutation is running.
func interruptedOperation(dir string) *operationMarker {
	var marker operationMarker
	if err := readPrivateJSON(filepath.Join(dir, operationFile), &marker, false); err != nil {
		if errors.Is(err, fs.ErrNotExist) {
			return nil
		}
		return &operationMarker{Operation: "unknown"}
	}
	return &marker
}

// readSettingsRaw returns the raw settings file for rollback, or nil.
func readSettingsRaw(dir string) []byte {
	data, err := os.ReadFile(filepath.Join(dir, settingsFile))
	if err != nil {
		return nil
	}
	return data
}

// restoreSettingsRaw puts back the settings file read by readSettingsRaw.
func restoreSettingsRaw(dir string, data []byte) error {
	path := filepath.Join(dir, settingsFile)
	if data == nil {
		err := os.Remove(path)
		if errors.Is(err, fs.ErrNotExist) {
			return nil
		}
		return err
	}
	return writeDefinition(path, data)
}
