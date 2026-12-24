//go:build unix

package service

import (
	"context"
	"errors"
	"io"
	"os"
	"sync"
	"time"

	"runfoundry/config"
)

// readyMessage is what an instance tells the launcher once it listens or
// fails to start.
type readyMessage struct {
	OK       bool      `json:"ok"`
	Code     string    `json:"code,omitempty"`
	Error    string    `json:"error,omitempty"`
	Metadata *Metadata `json:"metadata,omitempty"`
}

// Codes of a failed readyMessage.
const (
	codeAlreadyRunning = "already_running"
	codeFailed         = "failed"
)

// errAlreadyRunning means another instance holds the service lock.
var errAlreadyRunning = errors.New("RunFoundry is already running")

// lockRetry is how long an instance retries the service lock, since a
// status check holds it for a moment.
const lockRetry = time.Second

// runInstance serves RunFoundry as the profile's single instance: it takes
// the service lock, opens the control socket, writes the metadata once the
// server listens, and cleans up after it stops. report, when not nil,
// receives exactly one readyMessage.
func runInstance(ctx context.Context, dir string, cfg config.Config, run RunFunc, stdout io.Writer, report func(readyMessage)) error {
	var once sync.Once
	tell := func(message readyMessage) {
		if report != nil {
			once.Do(func() { report(message) })
		}
	}
	if err := ensurePrivateDir(dir); err != nil {
		tell(readyMessage{Code: codeFailed, Error: Redact(err.Error())})
		return err
	}
	lockCtx, cancelLock := context.WithTimeout(ctx, lockRetry)
	lock, err := waitLock(lockCtx, dirPath(dir, lockFile), 50*time.Millisecond)
	cancelLock()
	if errors.Is(err, errLocked) {
		meta, _ := readMetadata(dir)
		tell(readyMessage{Code: codeAlreadyRunning, Error: errAlreadyRunning.Error(), Metadata: meta})
		return errAlreadyRunning
	}
	if err != nil {
		tell(readyMessage{Code: codeFailed, Error: Redact(err.Error())})
		return err
	}
	defer lock.Unlock()
	// The lock is ours, so files left there belong to a stopped instance.
	removeInstanceFiles(dir)

	instanceID, err := randomID()
	if err != nil {
		tell(readyMessage{Code: codeFailed, Error: err.Error()})
		return err
	}
	ctx, cancel := context.WithCancel(ctx)
	defer cancel()
	var mu sync.Mutex
	meta := Metadata{PID: os.Getpid(), InstanceID: instanceID, StartedAt: time.Now().UTC().Truncate(time.Second),
		Live: cfg.Live, FullAccess: cfg.FullAccess, State: StateStarting}
	current := func() Metadata {
		mu.Lock()
		defer mu.Unlock()
		return meta
	}
	setState := func(state string) {
		mu.Lock()
		meta.State = state
		snapshot := meta
		mu.Unlock()
		if snapshot.Address != "" {
			writeMetadata(dir, snapshot)
		}
	}
	control, err := listenControl(dir, current, func() {
		setState(StateStopping)
		cancel()
	})
	if err != nil {
		tell(readyMessage{Code: codeFailed, Error: Redact(err.Error())})
		return err
	}
	defer func() {
		control.Close()
		removeInstanceFiles(dir)
	}()

	cfg.Ready = func(address string) {
		mu.Lock()
		meta.Address, meta.State = address, StateRunning
		snapshot := meta
		mu.Unlock()
		if err := writeMetadata(dir, snapshot); err != nil {
			tell(readyMessage{Code: codeFailed, Error: Redact(err.Error())})
			cancel()
			return
		}
		tell(readyMessage{OK: true, Metadata: &snapshot})
	}
	devNull, err := os.Open(os.DevNull)
	if err != nil {
		tell(readyMessage{Code: codeFailed, Error: err.Error()})
		return err
	}
	defer devNull.Close()
	err = run(ctx, cfg, devNull, stdout)
	setState(StateStopping)
	if err != nil {
		tell(readyMessage{Code: codeFailed, Error: Redact(err.Error())})
		return err
	}
	tell(readyMessage{Code: codeFailed, Error: "RunFoundry stopped before it was ready"})
	return nil
}

func dirPath(dir, name string) string { return dir + string(os.PathSeparator) + name }
