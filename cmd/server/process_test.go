//go:build unix

package main

import (
	"context"
	"net"
	"net/http"
	"os"
	"os/exec"
	"path/filepath"
	"strconv"
	"strings"
	"syscall"
	"testing"
	"time"

	"github.com/jackc/pgx/v5"
)

const testDatabaseURL = "postgres://localhost:5432/runfoundry?sslmode=disable"

// TestServiceLifecycle builds the real binary and drives the background
// service: start, duplicate start, status, Ctrl+C isolation, restart, stop.
// It needs the local Postgres database and runs demo mode only.
func TestServiceLifecycle(t *testing.T) {
	if testing.Short() {
		t.Skip("builds and runs the binary")
	}
	database := os.Getenv("RUNFOUNDRY_TEST_DATABASE_URL")
	if database == "" {
		database = testDatabaseURL
	}
	ctx, cancel := context.WithTimeout(context.Background(), 3*time.Second)
	conn, err := pgx.Connect(ctx, database)
	cancel()
	if err != nil {
		t.Skipf("Postgres is not available at %s: %v", database, err)
	}
	conn.Close(context.Background())

	work, err := os.MkdirTemp("/tmp", "rfproc")
	if err != nil {
		t.Fatal(err)
	}
	t.Cleanup(func() { os.RemoveAll(work) })
	binary := filepath.Join(work, "runfoundry")
	build := exec.Command("go", "build", "-o", binary, ".")
	if out, err := build.CombinedOutput(); err != nil {
		t.Fatalf("build: %v\n%s", err, out)
	}
	stateDir := filepath.Join(work, "state")
	port := freePort(t)
	run := func(args ...string) (string, int) {
		t.Helper()
		cmd := exec.Command(binary, args...)
		cmd.Env = append(os.Environ(), "RUNFOUNDRY_STATE_DIR="+stateDir, "RUNFOUNDRY_LIVE=", "RUNFOUNDRY_FULL_ACCESS=")
		out, err := cmd.CombinedOutput()
		code := 0
		if exit, ok := err.(*exec.ExitError); ok {
			code = exit.ExitCode()
		} else if err != nil {
			t.Fatalf("%v: %v", args, err)
		}
		return string(out), code
	}
	t.Cleanup(func() { run("stop") })

	out, code := run("start", "-live=false", "-port", strconv.Itoa(port), "-db", database)
	if code != 0 || !strings.Contains(out, "RunFoundry started successfully.") || !strings.Contains(out, "Mode         Demo") {
		t.Fatalf("start = %d:\n%s", code, out)
	}
	if strings.Contains(out, "postgres://") {
		t.Fatalf("start printed the database URL:\n%s", out)
	}
	url := "http://127.0.0.1:" + strconv.Itoa(port) + "/api/info"
	if resp, err := http.Get(url); err != nil {
		t.Fatalf("service not reachable: %v", err)
	} else {
		resp.Body.Close()
	}

	out, code = run("start", "-live=false", "-port", strconv.Itoa(port))
	if code != 0 || !strings.Contains(out, "RunFoundry is already running.") {
		t.Fatalf("duplicate start = %d:\n%s", code, out)
	}

	out, code = run("status")
	if code != 0 || !strings.Contains(out, "RunFoundry is running.") || !strings.Contains(out, "Full access  disabled") {
		t.Fatalf("status = %d:\n%s", code, out)
	}
	pid := statusPID(t, out)

	// The service runs in its own session: a Ctrl+C to the launching
	// terminal's process group does not reach it.
	if pgid, err := syscall.Getpgid(pid); err != nil || pgid == syscall.Getpgrp() {
		t.Fatalf("service process group = %d (%v), same as the test's", pgid, err)
	}
	if sid, err := getsid(pid); err == nil && sid != pid {
		t.Fatalf("service is not a session leader: sid %d", sid)
	}

	// restart keeps the previous (demo, restricted) settings.
	out, code = run("restart")
	if code != 0 || !strings.Contains(out, "Mode         Demo") || !strings.Contains(out, "Full access  disabled") ||
		!strings.Contains(out, ":"+strconv.Itoa(port)) {
		t.Fatalf("restart = %d:\n%s", code, out)
	}

	out, code = run("logs", "-n", "20")
	if code != 0 || !strings.Contains(out, "service starting") {
		t.Fatalf("logs = %d:\n%s", code, out)
	}

	out, code = run("stop")
	if code != 0 || !strings.Contains(out, "RunFoundry stopped.") {
		t.Fatalf("stop = %d:\n%s", code, out)
	}
	out, code = run("status")
	if code != 3 || !strings.Contains(out, "RunFoundry is stopped.") {
		t.Fatalf("status after stop = %d:\n%s", code, out)
	}
	if _, err := http.Get(url); err == nil {
		t.Fatal("service still answers after stop")
	}

	// Full access on a LAN address without a token is refused before any
	// process starts.
	out, code = run("start", "-live", "-full-access", "-bind", "0.0.0.0", "-port", strconv.Itoa(port))
	if code == 0 || !strings.Contains(out, "refusing to start with full access") {
		t.Fatalf("exposed full access = %d:\n%s", code, out)
	}
}

func freePort(t *testing.T) int {
	t.Helper()
	listener, err := net.Listen("tcp4", "127.0.0.1:0")
	if err != nil {
		t.Fatal(err)
	}
	defer listener.Close()
	return listener.Addr().(*net.TCPAddr).Port
}

func statusPID(t *testing.T, status string) int {
	t.Helper()
	for _, line := range strings.Split(status, "\n") {
		if fields := strings.Fields(line); len(fields) == 2 && fields[0] == "PID" {
			pid, err := strconv.Atoi(fields[1])
			if err == nil {
				return pid
			}
		}
	}
	t.Fatalf("no PID in status:\n%s", status)
	return 0
}

func getsid(pid int) (int, error) {
	sid, _, errno := syscall.RawSyscall(syscall.SYS_GETSID, uintptr(pid), 0, 0)
	if errno != 0 {
		return 0, errno
	}
	return int(sid), nil
}
