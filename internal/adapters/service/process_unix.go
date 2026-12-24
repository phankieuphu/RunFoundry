//go:build unix

package service

import (
	"bufio"
	"context"
	"encoding/json"
	"errors"
	"fmt"
	"io"
	"log"
	"log/slog"
	"os"
	"os/exec"
	"os/signal"
	"path/filepath"
	"syscall"
	"time"

	"runfoundry/config"
)

// envChild marks the detached service process, so it serves instead of
// launching yet another background process. The child removes it at once,
// so processes it starts never inherit it.
const envChild = "RUNFOUNDRY_SERVICE_CHILD"

// File descriptors the launcher passes to the child: the readiness pipe it
// writes one readyMessage to, and the pipe it reads its configuration
// (including secrets such as the auth token) from, instead of argv or env.
const (
	readyFD  = 3
	configFD = 4
)

// IsChild reports whether this process is the detached service.
func IsChild() bool { return os.Getenv(envChild) == "1" }

// RunChild serves RunFoundry as the detached service and returns the exit
// code. Its logs go to the redacting rotating log in the state directory.
func RunChild(run RunFunc) int {
	os.Unsetenv(envChild)
	readyPipe := os.NewFile(readyFD, "ready")
	configPipe := os.NewFile(configFD, "config")
	report := func(message readyMessage) {
		if readyPipe != nil {
			json.NewEncoder(readyPipe).Encode(message)
			readyPipe.Close()
		}
	}
	var cfg config.Config
	if configPipe == nil {
		report(readyMessage{Code: codeFailed, Error: "missing configuration"})
		return 2
	}
	err := json.NewDecoder(io.LimitReader(configPipe, 1<<20)).Decode(&cfg)
	configPipe.Close()
	if err != nil {
		report(readyMessage{Code: codeFailed, Error: "read configuration: " + err.Error()})
		return 2
	}
	dir, err := StateDir()
	if err == nil {
		err = ensurePrivateDir(dir)
	}
	if err != nil {
		report(readyMessage{Code: codeFailed, Error: Redact(err.Error())})
		return 1
	}
	logs, err := OpenLog(filepath.Join(dir, logsDir, logFile), MaxLogBytes, KeptLogFiles)
	if err != nil {
		report(readyMessage{Code: codeFailed, Error: Redact(err.Error())})
		return 1
	}
	defer logs.Close()
	slog.SetDefault(slog.New(slog.NewJSONHandler(logs, nil)))
	log.SetOutput(logs)

	// The service has its own session, so the launching terminal's Ctrl+C
	// and hang-up never reach it; ignore them anyway. stop asks over the
	// control socket; SIGTERM also shuts down gracefully.
	signal.Ignore(syscall.SIGINT, syscall.SIGHUP, syscall.SIGPIPE)
	ctx, stop := signal.NotifyContext(context.Background(), syscall.SIGTERM)
	defer stop()
	slog.Info("service starting", "pid", os.Getpid(), "live", cfg.Live, "full_access", cfg.FullAccess)
	err = runInstance(ctx, dir, cfg, run, logs, report)
	switch {
	case errors.Is(err, errAlreadyRunning):
		return 1
	case err != nil:
		slog.Error("service stopped with an error", "error", err)
		return 1
	}
	slog.Info("service stopped")
	return 0
}

// launch starts the detached service with cfg and waits up to cfg.ReadyTimeout
// for it to report. It returns errTimeout when it did not report in time.
func launch(ctx context.Context, dir string, cfg config.Config) (readyMessage, error) {
	exe, err := os.Executable()
	if err != nil {
		return readyMessage{}, err
	}
	if cfg.WorkflowsDir != "" {
		if cfg.WorkflowsDir, err = filepath.Abs(cfg.WorkflowsDir); err != nil {
			return readyMessage{}, err
		}
	}
	cfg.AuthToken = cfg.EffectiveAuthToken()
	payload, err := json.Marshal(cfg)
	if err != nil {
		return readyMessage{}, err
	}
	readyRead, readyWrite, err := os.Pipe()
	if err != nil {
		return readyMessage{}, err
	}
	defer readyRead.Close()
	configRead, configWrite, err := os.Pipe()
	if err != nil {
		readyWrite.Close()
		return readyMessage{}, err
	}
	defer configWrite.Close()
	if err := ensurePrivateDir(filepath.Join(dir, logsDir)); err != nil {
		return readyMessage{}, err
	}
	// Output the service writes outside its log (a crash) goes here.
	crash, err := os.OpenFile(filepath.Join(dir, logsDir, crashFile), os.O_WRONLY|os.O_APPEND|os.O_CREATE, 0o600)
	if err != nil {
		readyWrite.Close()
		configRead.Close()
		return readyMessage{}, err
	}
	devNull, err := os.Open(os.DevNull)
	if err != nil {
		crash.Close()
		readyWrite.Close()
		configRead.Close()
		return readyMessage{}, err
	}
	cmd := exec.Command(exe)
	cmd.Env = append(os.Environ(), envChild+"=1")
	cmd.Stdin, cmd.Stdout, cmd.Stderr = devNull, crash, crash
	// Only these descriptors are inherited: Go opens everything else
	// close-on-exec.
	cmd.ExtraFiles = []*os.File{readyWrite, configRead}
	// A new session detaches the service from the terminal: its Ctrl+C
	// and hang-up do not reach it.
	cmd.SysProcAttr = &syscall.SysProcAttr{Setsid: true}
	err = cmd.Start()
	devNull.Close()
	crash.Close()
	readyWrite.Close()
	configRead.Close()
	if err != nil {
		return readyMessage{}, fmt.Errorf("start background service: %w", err)
	}
	pid := cmd.Process.Pid
	cmd.Process.Release()
	if _, err := configWrite.Write(payload); err != nil {
		return readyMessage{}, fmt.Errorf("configure background service: %w", err)
	}
	configWrite.Close()

	result := make(chan readyMessage, 1)
	go func() {
		var message readyMessage
		line, err := bufio.NewReader(io.LimitReader(readyRead, 1<<20)).ReadBytes('\n')
		if err != nil && len(line) == 0 || json.Unmarshal(line, &message) != nil {
			message = readyMessage{Code: codeFailed, Error: fmt.Sprintf("the service (PID %d) exited before it was ready", pid)}
		}
		result <- message
	}()
	timer := time.NewTimer(cfg.ReadyTimeout)
	defer timer.Stop()
	select {
	case message := <-result:
		return message, nil
	case <-timer.C:
		return readyMessage{Metadata: &Metadata{PID: pid}}, errTimeout
	case <-ctx.Done():
		return readyMessage{Metadata: &Metadata{PID: pid}}, ctx.Err()
	}
}

var errTimeout = errors.New("timed out")
