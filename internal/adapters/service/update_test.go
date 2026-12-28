//go:build unix

package service

import (
	"bytes"
	"context"
	"os"
	"path/filepath"
	"strings"
	"testing"
	"time"

	"runfoundry/config"
)

func TestCannotAutoRestartStandalone(t *testing.T) {
	dir := t.TempDir()
	m := &Manager{Dir: dir}

	// No settings file yet → safe to restart.
	if reason := m.cannotAutoRestartStandalone(); reason != "" {
		t.Fatalf("no settings: got %q", reason)
	}

	// Auth required without env token → refuse auto-restart.
	t.Setenv(config.EnvAuthToken, "")
	if err := saveSettings(dir, config.ServiceSettings{Live: true, AuthRequired: true}); err != nil {
		t.Fatal(err)
	}
	if reason := m.cannotAutoRestartStandalone(); !strings.Contains(reason, "auth token") {
		t.Fatalf("auth required: got %q", reason)
	}

	// Env token supplied → safe.
	t.Setenv(config.EnvAuthToken, "secret-token")
	if reason := m.cannotAutoRestartStandalone(); reason != "" {
		t.Fatalf("auth token present: got %q", reason)
	}

	// Different database fingerprint → refuse auto-restart.
	t.Setenv("RUNFOUNDRY_DATABASE_URL", "")
	t.Setenv("DATABASE_URL", "")
	if err := saveSettings(dir, config.ServiceSettings{
		Live:                true,
		DatabaseFingerprint: config.DatabaseFingerprint("postgres://localhost:5432/custom"),
	}); err != nil {
		t.Fatal(err)
	}
	if reason := m.cannotAutoRestartStandalone(); !strings.Contains(reason, "different database") {
		t.Fatalf("db mismatch: got %q", reason)
	}
}

func TestExecUpdatedRunsTargetBinary(t *testing.T) {
	dir := t.TempDir()
	marker := filepath.Join(dir, "args.txt")
	script := filepath.Join(dir, "runfoundry")
	body := "#!/bin/sh\nprintf '%s' \"$*\" > " + marker + "\necho restarted\n"
	if err := os.WriteFile(script, []byte(body), 0o755); err != nil {
		t.Fatal(err)
	}
	var out, errOut bytes.Buffer
	m := &Manager{Dir: dir, Out: &out, Err: &errOut}
	code := m.execUpdated(context.Background(), script, config.CommandRestart, "-stop-timeout", (10 * time.Second).String())
	if code != ExitOK {
		t.Fatalf("code = %d, stderr = %s", code, errOut.String())
	}
	got, err := os.ReadFile(marker)
	if err != nil {
		t.Fatal(err)
	}
	if string(got) != "restart -stop-timeout 10s" {
		t.Fatalf("args = %q", got)
	}
	if !strings.Contains(out.String(), "restarted") {
		t.Fatalf("stdout = %q", out.String())
	}
}
