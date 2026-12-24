//go:build unix

package service

import (
	"bytes"
	"context"
	"errors"
	"io"
	"net/http"
	"net/http/httptest"
	"os"
	"path/filepath"
	"strings"
	"testing"
	"time"

	"runfoundry/config"
)

// shortDir returns a temporary directory short enough for a Unix socket
// path (t.TempDir can exceed the limit on macOS).
func shortDir(t *testing.T) string {
	t.Helper()
	dir, err := os.MkdirTemp("/tmp", "rfsvc")
	if err != nil {
		t.Fatal(err)
	}
	t.Cleanup(func() { os.RemoveAll(dir) })
	return dir
}

func TestLockIsExclusive(t *testing.T) {
	path := filepath.Join(shortDir(t), "service.lock")
	first, err := tryLock(path)
	if err != nil {
		t.Fatal(err)
	}
	if _, err := tryLock(path); !errors.Is(err, errLocked) {
		t.Fatalf("second lock: %v, want errLocked", err)
	}
	if locked, err := isLocked(path); err != nil || !locked {
		t.Fatalf("isLocked = %v, %v", locked, err)
	}
	first.Unlock()
	second, err := tryLock(path)
	if err != nil {
		t.Fatalf("lock after unlock: %v", err)
	}
	second.Unlock()
}

func TestRedact(t *testing.T) {
	secrets := []string{"s3cr3tTokenValue", "hunter2pw", "sk-ant-abcdefghijklmnopqrstuvwx", "ghp_abcdefghijklmnopqrstuvwxyz0123"}
	text := strings.Join([]string{
		"Authorization: Bearer s3cr3tTokenValue",
		`{"authorization":"Bearer s3cr3tTokenValue"}`,
		"connect postgres://runner:hunter2pw@db:5432/runfoundry failed",
		"RUNFOUNDRY_AUTH_TOKEN=s3cr3tTokenValue",
		`"api_key":"s3cr3tTokenValue"`,
		"runfoundry -auth-token s3cr3tTokenValue",
		"--auth-token=s3cr3tTokenValue",
		"password=hunter2pw",
		"key sk-ant-abcdefghijklmnopqrstuvwx and ghp_abcdefghijklmnopqrstuvwxyz0123",
	}, "\n")
	got := Redact(text)
	for _, secret := range secrets {
		if strings.Contains(got, secret) {
			t.Errorf("secret %q survived:\n%s", secret, got)
		}
	}
	for _, keep := range []string{"postgres://runner:", "@db:5432/runfoundry", "Authorization"} {
		if !strings.Contains(got, keep) {
			t.Errorf("lost %q:\n%s", keep, got)
		}
	}
	prose := "set -auth-token or RUNFOUNDRY_AUTH_TOKEN to protect the API"
	if Redact(prose) != prose {
		t.Errorf("prose changed: %q", Redact(prose))
	}
}

func TestRotatingWriter(t *testing.T) {
	dir := filepath.Join(shortDir(t), "logs")
	path := filepath.Join(dir, "runfoundry.log")
	w, err := OpenLog(path, 100, 2)
	if err != nil {
		t.Fatal(err)
	}
	line := "token=abcdefghijk " + strings.Repeat("x", 40) + "\n"
	for i := 0; i < 10; i++ {
		if n, err := w.Write([]byte(line)); err != nil || n != len(line) {
			t.Fatalf("write: %d, %v", n, err)
		}
	}
	w.Close()
	for _, name := range []string{path, path + ".1", path + ".2"} {
		info, err := os.Stat(name)
		if err != nil {
			t.Fatal(err)
		}
		if info.Mode().Perm() != 0o600 {
			t.Errorf("%s mode = %v, want 0600", name, info.Mode().Perm())
		}
		if info.Size() > 100 {
			t.Errorf("%s has %d bytes, over the limit", name, info.Size())
		}
		data, _ := os.ReadFile(name)
		if strings.Contains(string(data), "abcdefghijk") {
			t.Errorf("%s holds an unredacted secret", name)
		}
	}
	if _, err := os.Stat(path + ".3"); !os.IsNotExist(err) {
		t.Errorf("kept more than 2 rotated files: %v", err)
	}
	if info, _ := os.Stat(dir); info.Mode().Perm() != 0o700 {
		t.Errorf("log dir mode = %v, want 0700", info.Mode().Perm())
	}
	// Each file holds one line here; tail reads the newest rotated one too.
	lines, err := tailLines(path, 3)
	if err != nil || len(lines) != 2 {
		t.Fatalf("tail = %q, %v", lines, err)
	}
}

// fakeServer is a RunFunc that serves health checks until ctx ends.
func fakeServer(seen chan<- config.Config) RunFunc {
	return func(ctx context.Context, cfg config.Config, _ io.Reader, out io.Writer) error {
		server := httptest.NewServer(http.HandlerFunc(func(w http.ResponseWriter, r *http.Request) {}))
		defer server.Close()
		if seen != nil {
			seen <- cfg
		}
		cfg.Ready(strings.TrimPrefix(server.URL, "http://"))
		<-ctx.Done()
		return nil
	}
}

func startInstance(t *testing.T, dir string, cfg config.Config) (<-chan readyMessage, <-chan error, context.CancelFunc) {
	t.Helper()
	ctx, cancel := context.WithCancel(context.Background())
	ready := make(chan readyMessage, 1)
	done := make(chan error, 1)
	finished := make(chan struct{})
	go func() {
		defer close(finished)
		done <- runInstance(ctx, dir, cfg, fakeServer(nil), io.Discard, func(m readyMessage) { ready <- m })
	}()
	t.Cleanup(func() {
		cancel()
		select {
		case <-finished:
		case <-time.After(5 * time.Second):
			t.Error("instance did not stop")
		}
	})
	return ready, done, cancel
}

func TestInstanceLifecycle(t *testing.T) {
	dir := shortDir(t)
	cfg := config.Config{Command: config.CommandStart, Live: true, FullAccess: true,
		AuthToken: "super-secret-token", Database: "postgres://runner:hunter2pw@db/runfoundry"}
	ready, done, _ := startInstance(t, dir, cfg)
	message := <-ready
	if !message.OK || message.Metadata == nil || message.Metadata.Address == "" {
		t.Fatalf("ready = %+v", message)
	}

	// The metadata describes the instance without any secret.
	data, err := os.ReadFile(filepath.Join(dir, metadataFile))
	if err != nil {
		t.Fatal(err)
	}
	for _, secret := range []string{"super-secret-token", "hunter2pw", "postgres://"} {
		if bytes.Contains(data, []byte(secret)) {
			t.Fatalf("service.json contains %q: %s", secret, data)
		}
	}
	if !bytes.Contains(data, []byte(message.Metadata.InstanceID)) || !bytes.Contains(data, []byte(`"fullAccess": true`)) {
		t.Fatalf("service.json = %s", data)
	}
	if info, _ := os.Stat(filepath.Join(dir, socketFile)); info.Mode().Perm() != 0o600 {
		t.Errorf("socket mode = %v", info.Mode().Perm())
	}

	// A second instance of the profile is refused.
	second := make(chan readyMessage, 1)
	err = runInstance(context.Background(), dir, cfg, fakeServer(nil), io.Discard, func(m readyMessage) { second <- m })
	if !errors.Is(err, errAlreadyRunning) {
		t.Fatalf("second instance: %v", err)
	}
	if m := <-second; m.Code != codeAlreadyRunning || m.Metadata == nil || m.Metadata.PID != os.Getpid() {
		t.Fatalf("second ready = %+v", m)
	}

	// The control socket needs the instance's secret.
	if _, err := callControlWith(context.Background(), filepath.Join(dir, socketFile), "wrong", opShutdown); err == nil {
		t.Fatal("wrong secret accepted")
	}

	var out, errOut bytes.Buffer
	manager := &Manager{Dir: dir, Out: &out, Err: &errOut}
	if code := manager.Status(context.Background()); code != ExitOK {
		t.Fatalf("status = %d: %s%s", code, out.String(), errOut.String())
	}
	if !strings.Contains(out.String(), "RunFoundry is running") || !strings.Contains(out.String(), "ENABLED") {
		t.Fatalf("status output:\n%s", out.String())
	}
	out.Reset()
	if code := manager.stop(context.Background(), 5*time.Second, false); code != ExitOK {
		t.Fatalf("stop = %d: %s", code, errOut.String())
	}
	if err := <-done; err != nil {
		t.Fatalf("instance: %v", err)
	}
	for _, name := range []string{metadataFile, socketFile, secretFile} {
		if _, err := os.Stat(filepath.Join(dir, name)); !os.IsNotExist(err) {
			t.Errorf("%s left behind: %v", name, err)
		}
	}
	out.Reset()
	if code := manager.Status(context.Background()); code != ExitStopped {
		t.Fatalf("status after stop = %d: %s", code, out.String())
	}
	out.Reset()
	if code := manager.stop(context.Background(), time.Second, false); code != ExitOK || !strings.Contains(out.String(), "not running") {
		t.Fatalf("stop when stopped = %d: %s", code, out.String())
	}
}

func TestStaleMetadataIsCleaned(t *testing.T) {
	dir := shortDir(t)
	// A crashed instance left its files but no lock.
	if err := writeMetadata(dir, Metadata{PID: 999999, InstanceID: "old", Address: "127.0.0.1:1", State: StateRunning}); err != nil {
		t.Fatal(err)
	}
	os.WriteFile(filepath.Join(dir, secretFile), []byte("old"), 0o600)
	var out bytes.Buffer
	manager := &Manager{Dir: dir, Out: &out, Err: &out}
	if code := manager.Status(context.Background()); code != ExitStopped {
		t.Fatalf("status = %d: %s", code, out.String())
	}
	if code := manager.stop(context.Background(), time.Second, true); code != ExitOK {
		t.Fatalf("stop = %d: %s", code, out.String())
	}
	if _, err := os.Stat(filepath.Join(dir, metadataFile)); !os.IsNotExist(err) {
		t.Fatalf("stale metadata kept: %v", err)
	}
	// A new instance starts despite the leftovers.
	ready, _, _ := startInstance(t, dir, config.Config{})
	if m := <-ready; !m.OK {
		t.Fatalf("restart after crash: %+v", m)
	}
}

func TestLogsCommand(t *testing.T) {
	dir := shortDir(t)
	var out bytes.Buffer
	manager := &Manager{Dir: dir, Out: &out, Err: &out}
	if code := manager.Logs(context.Background(), 10, false); code != ExitOK || !strings.Contains(out.String(), "No service logs") {
		t.Fatalf("logs without a file = %d: %s", code, out.String())
	}
	w, err := OpenLog(filepath.Join(dir, logsDir, logFile), MaxLogBytes, KeptLogFiles)
	if err != nil {
		t.Fatal(err)
	}
	for _, line := range []string{"one", "two", "three"} {
		w.Write([]byte(line + "\n"))
	}
	out.Reset()
	if code := manager.Logs(context.Background(), 2, false); code != ExitOK || out.String() != "two\nthree\n" {
		t.Fatalf("logs = %d: %q", code, out.String())
	}

	// Following prints new lines until ctx ends.
	ctx, cancel := context.WithCancel(context.Background())
	followed := &syncBuffer{}
	finished := make(chan struct{})
	go func() {
		follow(ctx, filepath.Join(dir, logsDir, logFile), followed, 20*time.Millisecond)
		close(finished)
	}()
	time.Sleep(100 * time.Millisecond)
	w.Write([]byte("four Authorization: Bearer abcdefgh\n"))
	deadline := time.Now().Add(3 * time.Second)
	for !strings.Contains(followed.String(), "four") && time.Now().Before(deadline) {
		time.Sleep(20 * time.Millisecond)
	}
	cancel()
	<-finished
	w.Close()
	if got := followed.String(); !strings.Contains(got, "four") || strings.Contains(got, "abcdefgh") || strings.Contains(got, "three") {
		t.Fatalf("followed %q", got)
	}
}
