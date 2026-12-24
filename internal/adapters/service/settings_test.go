//go:build unix

package service

import (
	"bytes"
	"context"
	"io"
	"os"
	"path/filepath"
	"strings"
	"testing"
	"time"

	"runfoundry/config"
	"runfoundry/internal/adapters/localsession"
)

func loadCommand(t *testing.T, args ...string) config.Config {
	t.Helper()
	t.Setenv(config.EnvLive, "")
	t.Setenv(config.EnvFullAccess, "")
	cfg, err := config.Load("runfoundry", args, io.Discard)
	if err != nil {
		t.Fatal(err)
	}
	return cfg
}

// Unreadable saved settings must not turn a restricted service into one
// with full access: restart refuses before stopping anything, unless the
// access mode is given explicitly.
func TestRestartRefusesUnreadableSettings(t *testing.T) {
	dir := shortDir(t)
	ready, _, _ := startInstance(t, dir, config.Config{Live: true, FullAccess: false})
	if m := <-ready; !m.OK {
		t.Fatalf("ready = %+v", m)
	}
	if err := os.WriteFile(filepath.Join(dir, settingsFile), []byte("{not json"), 0o600); err != nil {
		t.Fatal(err)
	}
	var out, errOut bytes.Buffer
	manager := &Manager{Dir: dir, Out: &out, Err: &errOut}
	for _, command := range []string{"restart", "start"} {
		errOut.Reset()
		if code := manager.Run(context.Background(), loadCommand(t, command), nil); code != ExitUsage {
			t.Fatalf("%s = %d: %s%s", command, code, out.String(), errOut.String())
		}
		if !strings.Contains(errOut.String(), "will not guess its access mode") || !strings.Contains(errOut.String(), "Nothing was stopped") {
			t.Fatalf("%s message:\n%s", command, errOut.String())
		}
	}
	// The running instance was left alone.
	if running, err := isLocked(filepath.Join(dir, lockFile)); err != nil || !running {
		t.Fatalf("instance stopped: %v %v", running, err)
	}

	// Credentials that cannot be recovered are refused the same way.
	if err := saveSettings(dir, config.ServiceSettings{Live: true, AuthRequired: true, MaxParallel: 4, Timeout: time.Minute}); err != nil {
		t.Fatal(err)
	}
	t.Setenv(config.EnvAuthToken, "")
	errOut.Reset()
	if code := manager.Run(context.Background(), loadCommand(t, "restart"), nil); code != ExitUsage || !strings.Contains(errOut.String(), "auth token") {
		t.Fatalf("restart without token = %d: %s", code, errOut.String())
	}
	if running, _ := isLocked(filepath.Join(dir, lockFile)); !running {
		t.Fatal("instance stopped although the restart was refused")
	}
}

func TestOpenPrintsSignInLink(t *testing.T) {
	dir := shortDir(t)
	keyFile := filepath.Join(dir, "session.key")
	t.Setenv(localsession.EnvKeyFile, keyFile)
	var out, errOut bytes.Buffer
	manager := &Manager{Dir: dir, Out: &out, Err: &errOut}
	if code := manager.Open(context.Background(), ""); code != ExitStopped {
		t.Fatalf("open while stopped = %d: %s", code, out.String())
	}
	ready, _, _ := startInstance(t, dir, config.Config{Live: true})
	message := <-ready
	if !message.OK {
		t.Fatalf("ready = %+v", message)
	}
	out.Reset()
	if code := manager.Open(context.Background(), ""); code != ExitOK {
		t.Fatalf("open = %d: %s", code, errOut.String())
	}
	key, err := localsession.LoadKey(keyFile)
	if err != nil {
		t.Fatal(err)
	}
	prefix := message.Metadata.URL() + localsession.LoginPath + "?code="
	i := strings.Index(out.String(), prefix)
	if i < 0 {
		t.Fatalf("output:\n%s", out.String())
	}
	code := strings.Fields(out.String()[i+len(prefix):])[0]
	if !localsession.ValidLoginCode(key, code, time.Now()) {
		t.Fatalf("code %q is not valid", code)
	}
	// A token-protected service has no local sign-in.
	if err := saveSettings(dir, config.ServiceSettings{AuthRequired: true}); err != nil {
		t.Fatal(err)
	}
	if code := manager.Open(context.Background(), ""); code != ExitUsage {
		t.Fatalf("open with token = %d", code)
	}
}
