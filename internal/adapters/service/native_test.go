//go:build unix

package service

import (
	"bytes"
	"context"
	"errors"
	"fmt"
	"io"
	"os"
	"os/exec"
	"path/filepath"
	"strings"
	"sync"
	"testing"
	"time"

	"runfoundry/config"
)

// fakeRunner records native manager commands and answers from a script.
type fakeRunner struct {
	mu      sync.Mutex
	calls   []string
	answers func(args []string) (string, error)
}

func (r *fakeRunner) Run(_ context.Context, name string, args ...string) (string, error) {
	r.mu.Lock()
	r.calls = append(r.calls, filepath.Base(name)+" "+strings.Join(args, " "))
	r.mu.Unlock()
	if r.answers != nil {
		return r.answers(args)
	}
	return "", nil
}

func (r *fakeRunner) called(prefix string) bool {
	r.mu.Lock()
	defer r.mu.Unlock()
	for _, call := range r.calls {
		if strings.HasPrefix(call, prefix) {
			return true
		}
	}
	return false
}

func testSpec(dir string) NativeSpec {
	return NativeSpec{Executable: filepath.Join(dir, "my bin", "run%foundry$x"), Args: workerArgs,
		WorkDir: filepath.Join(dir, `home "quoted"`), StateDir: filepath.Join(dir, "state & <dir>"),
		Path: "/usr/bin:/bin"}
}

func TestSystemdRender(t *testing.T) {
	dir := shortDir(t)
	adapter := &systemdAdapter{unit: "runfoundry.service", unitDir: dir, tool: "/usr/bin/systemctl", runner: &fakeRunner{}}
	unit, err := adapter.Render(testSpec(dir))
	if err != nil {
		t.Fatal(err)
	}
	text := string(unit)
	for _, want := range []string{
		ownerMarker,
		`ExecStart="` + dir + `/my bin/run%%foundry$$x" "service" "run"`,
		`WorkingDirectory=` + dir + `/home "quoted"`,
		`Environment="RUNFOUNDRY_STATE_DIR=` + dir + `/state & <dir>"`,
		"Restart=on-failure", "RestartSec=5", "StartLimitBurst=5", "StandardOutput=null",
		"StandardError=append:" + dir + "/state & <dir>/logs/crash.log", "WantedBy=default.target",
	} {
		if !strings.Contains(text, want) {
			t.Errorf("unit lacks %q:\n%s", want, text)
		}
	}
	bad := testSpec(dir)
	bad.Executable += "\nExecStartPre=/bin/evil"
	if _, err := adapter.Render(bad); err == nil {
		t.Fatal("a newline in a path was accepted")
	}
	bad = testSpec(dir)
	bad.WorkDir = "relative"
	if _, err := adapter.Render(bad); err == nil {
		t.Fatal("a relative path was accepted")
	}
	if analyze, err := exec.LookPath("systemd-analyze"); err == nil {
		path := filepath.Join(dir, "runfoundry.service")
		spec := testSpec(dir)
		spec.Executable = "/bin/true"
		data, _ := adapter.Render(spec)
		os.WriteFile(path, data, 0o600)
		if out, err := exec.Command(analyze, "--user", "verify", path).CombinedOutput(); err != nil &&
			bytes.Contains(out, []byte("runfoundry.service:")) {
			t.Errorf("systemd-analyze verify: %v\n%s", err, out)
		}
	}
}

func TestLaunchdRender(t *testing.T) {
	dir := shortDir(t)
	adapter := &launchdAdapter{label: "com.runfoundry.agent", agentsDir: filepath.Join(dir, "LaunchAgents"),
		privateDir: filepath.Join(dir, "private"), uid: 501, runner: &fakeRunner{}}
	plist, err := adapter.Render(testSpec(dir))
	if err != nil {
		t.Fatal(err)
	}
	text := string(plist)
	for _, want := range []string{ownerMarker, "<string>com.runfoundry.agent</string>", "state &amp; &lt;dir&gt;",
		"home &#34;quoted&#34;", "<key>SuccessfulExit</key>\n\t\t<false/>", "<key>ThrottleInterval</key>",
		"<string>/dev/null</string>", "<string>service</string>\n\t\t<string>run</string>"} {
		if !strings.Contains(text, want) {
			t.Errorf("plist lacks %q:\n%s", want, text)
		}
	}
	if plutil, err := exec.LookPath("plutil"); err == nil {
		path := filepath.Join(dir, "agent.plist")
		os.WriteFile(path, plist, 0o600)
		if out, err := exec.Command(plutil, "-lint", path).CombinedOutput(); err != nil {
			t.Fatalf("plutil -lint: %v\n%s", err, out)
		}
	}
}

func TestSystemdAdapterCommands(t *testing.T) {
	dir := shortDir(t)
	runner := &fakeRunner{answers: func(args []string) (string, error) {
		if len(args) > 1 && args[1] == "show" && len(args) > 2 && args[2] == "runfoundry.service" {
			return "LoadState=loaded\nActiveState=activating\nSubState=auto-restart\nUnitFileState=enabled\nMainPID=0\n", nil
		}
		return "", nil
	}}
	adapter := &systemdAdapter{unit: "runfoundry.service", unitDir: filepath.Join(dir, "user"), tool: "/usr/bin/systemctl", runner: runner}
	spec := testSpec(dir)
	definition, _ := adapter.Render(spec)
	if err := adapter.Install(context.Background(), spec, definition); err != nil {
		t.Fatal(err)
	}
	if info, err := os.Stat(adapter.DefinitionPath(false)); err != nil || info.Mode().Perm() != 0o600 {
		t.Fatalf("unit file: %v %v", info, err)
	}
	if !runner.called("systemctl --user daemon-reload") {
		t.Fatalf("calls = %v", runner.calls)
	}
	state, err := adapter.Inspect(context.Background())
	if err != nil {
		t.Fatal(err)
	}
	if !state.Registered || !state.Active || !state.AtLogin {
		t.Fatalf("state = %+v", state)
	}
	adapter.SetLogin(context.Background(), spec, definition, true)
	adapter.Start(context.Background(), spec)
	for _, want := range []string{"systemctl --user enable runfoundry.service", "systemctl --user reset-failed runfoundry.service",
		"systemctl --user start runfoundry.service"} {
		if !runner.called(want) {
			t.Errorf("missing %q in %v", want, runner.calls)
		}
	}
	if err := adapter.Uninstall(context.Background()); err != nil {
		t.Fatal(err)
	}
	if _, err := os.Stat(adapter.DefinitionPath(false)); !os.IsNotExist(err) {
		t.Fatalf("unit file kept: %v", err)
	}

	// A unit RunFoundry did not write is never replaced or removed.
	os.WriteFile(adapter.DefinitionPath(false), []byte("[Service]\nExecStart=/usr/bin/other\n"), 0o644)
	if err := adapter.Install(context.Background(), spec, definition); err == nil || !strings.Contains(err.Error(), "not written by RunFoundry") {
		t.Fatalf("install over a foreign unit: %v", err)
	}
	if err := adapter.Uninstall(context.Background()); err == nil {
		t.Fatal("uninstall removed a foreign unit")
	}
	if data, _ := os.ReadFile(adapter.DefinitionPath(false)); !bytes.Contains(data, []byte("/usr/bin/other")) {
		t.Fatal("foreign unit changed")
	}
}

func TestLaunchdAdapterCommands(t *testing.T) {
	dir := shortDir(t)
	loaded := false
	runner := &fakeRunner{}
	runner.answers = func(args []string) (string, error) {
		switch args[0] {
		case "print":
			if strings.Count(args[1], "/") == 1 {
				return "", nil // the domain
			}
			if !loaded {
				return "Could not find service", &CommandError{Command: "launchctl print", ExitCode: 113}
			}
			return "com.runfoundry.agent = {\n\tstate = running\n\tpid = 4242\n}\n", nil
		case "bootstrap":
			loaded = true
		case "bootout":
			loaded = false
		}
		return "", nil
	}
	adapter := &launchdAdapter{label: "com.runfoundry.agent", agentsDir: filepath.Join(dir, "LaunchAgents"),
		privateDir: filepath.Join(dir, "private"), uid: 501, tool: "/bin/launchctl", runner: runner}
	spec := testSpec(dir)
	definition, _ := adapter.Render(spec)
	ctx := context.Background()
	if err := adapter.Install(ctx, spec, definition); err != nil {
		t.Fatal(err)
	}
	if !runner.called("launchctl bootstrap gui/501 " + adapter.DefinitionPath(false)) {
		t.Fatalf("calls = %v", runner.calls)
	}
	state, _ := adapter.Inspect(ctx)
	if !state.Registered || !state.Active || state.AtLogin || state.PID != 4242 {
		t.Fatalf("state = %+v", state)
	}
	// Enabling login startup moves the definition into LaunchAgents
	// without reloading (and so without starting) the job.
	runner.calls = nil
	if err := adapter.SetLogin(ctx, spec, definition, true); err != nil {
		t.Fatal(err)
	}
	if runner.called("launchctl bootstrap") || runner.called("launchctl bootout") {
		t.Fatalf("SetLogin reloaded the job: %v", runner.calls)
	}
	if _, err := os.Stat(adapter.DefinitionPath(true)); err != nil {
		t.Fatal(err)
	}
	if _, err := os.Stat(adapter.DefinitionPath(false)); !os.IsNotExist(err) {
		t.Fatalf("private definition kept: %v", err)
	}
	if state, _ := adapter.Inspect(ctx); !state.AtLogin {
		t.Fatalf("state = %+v", state)
	}
	// Stop boots the job out, so KeepAlive cannot respawn it.
	if err := adapter.Stop(ctx); err != nil || loaded {
		t.Fatalf("stop: %v loaded=%v", err, loaded)
	}
	if state, _ := adapter.Inspect(ctx); state.Active || !state.Registered {
		t.Fatalf("state after stop = %+v", state)
	}
	runner.calls = nil
	if err := adapter.Stop(ctx); err != nil || runner.called("launchctl bootout") {
		t.Fatalf("second stop: %v %v", err, runner.calls)
	}
	spec.AtLogin = true
	if err := adapter.Start(ctx, spec); err != nil || !loaded {
		t.Fatalf("start: %v", err)
	}
	if err := adapter.Uninstall(ctx); err != nil {
		t.Fatal(err)
	}
	for _, path := range adapter.DefinitionPaths() {
		if _, err := os.Stat(path); !os.IsNotExist(err) {
			t.Fatalf("%s kept: %v", path, err)
		}
	}
}

func TestCommandErrorIsRedactedAndBounded(t *testing.T) {
	_, err := execRunner{timeout: 5 * time.Second}.Run(context.Background(), "/bin/sh", "-c",
		"echo 'postgres://u:hunter2pw@h/db'; printf '%5000s' x; exit 7")
	if exitCode(err) != 7 {
		t.Fatalf("err = %v", err)
	}
	if strings.Contains(err.Error(), "hunter2pw") || len(err.Error()) > maxCommandOutput+200 {
		t.Fatalf("error not redacted or bounded (%d bytes)", len(err.Error()))
	}
}

func TestManagedSecretsFile(t *testing.T) {
	dir := shortDir(t)
	path := filepath.Join(dir, secretsFile)
	if secrets, err := loadManagedSecrets(dir); err != nil || secrets.AuthToken != "" {
		t.Fatalf("missing file: %+v %v", secrets, err)
	}
	write := func(content string, mode os.FileMode) {
		os.Remove(path)
		if err := os.WriteFile(path, []byte(content), mode); err != nil {
			t.Fatal(err)
		}
		os.Chmod(path, mode)
	}
	write(`{"schemaVersion":1,"authToken":"tok-123456789","databaseUrl":"postgres://u:pw@h/db"}`, 0o600)
	secrets, err := loadManagedSecrets(dir)
	if err != nil || secrets.AuthToken != "tok-123456789" || secrets.DatabaseURL != "postgres://u:pw@h/db" {
		t.Fatalf("secrets = %+v, %v", secrets, err)
	}
	write(`{"schemaVersion":1,"authToken":"tok-123456789"}`, 0o644)
	if _, err := loadManagedSecrets(dir); err == nil || !strings.Contains(err.Error(), "chmod 600") {
		t.Fatalf("world-readable file: %v", err)
	}
	write(`{"schemaVersion":1,"authTokn":"tok-123456789"}`, 0o600)
	if _, err := loadManagedSecrets(dir); err == nil || strings.Contains(err.Error(), "tok-123456789") {
		t.Fatalf("unknown field: %v", err)
	}
	write(`{"schemaVersion":2}`, 0o600)
	if _, err := loadManagedSecrets(dir); err == nil {
		t.Fatal("unknown schema accepted")
	}
	os.Remove(path)
	target := filepath.Join(dir, "elsewhere.json")
	os.WriteFile(target, []byte(`{"schemaVersion":1}`), 0o600)
	os.Symlink(target, path)
	if _, err := loadManagedSecrets(dir); err == nil || !strings.Contains(err.Error(), "symbolic link") {
		t.Fatalf("symlink: %v", err)
	}
}

// fakeNative is a native manager that runs the managed worker in-process
// and, like Restart=on-failure, relaunches it after an unsuccessful exit.
type fakeNative struct {
	t        *testing.T
	stateDir string
	defDir   string
	run      RunFunc
	logs     *RotatingWriter

	mu         sync.Mutex
	registered bool
	atLogin    bool
	cancel     context.CancelFunc
	done       chan struct{}
	launches   int
	startErr   error
	installs   int
}

func newFakeNative(t *testing.T, stateDir string, run RunFunc) *fakeNative {
	logs, err := OpenLog(filepath.Join(stateDir, logsDir, logFile), MaxLogBytes, KeptLogFiles)
	if err != nil {
		t.Fatal(err)
	}
	f := &fakeNative{t: t, stateDir: stateDir, defDir: filepath.Join(stateDir, "units"), run: run, logs: logs}
	t.Cleanup(func() {
		f.Stop(context.Background())
		logs.Close()
	})
	return f
}

func (f *fakeNative) Name() string  { return "fake" }
func (f *fakeNative) Label() string { return "runfoundry-test" }
func (f *fakeNative) DefinitionPath(bool) string {
	return filepath.Join(f.defDir, "runfoundry-test.unit")
}
func (f *fakeNative) DefinitionPaths() []string       { return []string{f.DefinitionPath(false)} }
func (f *fakeNative) Available(context.Context) error { return nil }

func (f *fakeNative) Render(spec NativeSpec) ([]byte, error) {
	if err := spec.validate(); err != nil {
		return nil, err
	}
	return []byte(fmt.Sprintf("# %s\nexec=%q args=%q state=%q path=%q\n", ownerMarker, spec.Executable, spec.Args, spec.StateDir, spec.Path)), nil
}

func (f *fakeNative) Inspect(context.Context) (NativeState, error) {
	f.mu.Lock()
	defer f.mu.Unlock()
	state := NativeState{Registered: f.registered, AtLogin: f.atLogin, Detail: "inactive"}
	if f.done != nil {
		select {
		case <-f.done:
		default:
			state.Active, state.PID, state.Detail = true, os.Getpid(), "active"
		}
	}
	return state, nil
}

func (f *fakeNative) Install(_ context.Context, _ NativeSpec, definition []byte) error {
	if err := checkForeign(f.DefinitionPaths()); err != nil {
		return err
	}
	if err := writeDefinition(f.DefinitionPath(false), definition); err != nil {
		return err
	}
	f.mu.Lock()
	f.registered = true
	f.installs++
	f.mu.Unlock()
	return nil
}

func (f *fakeNative) SetLogin(_ context.Context, _ NativeSpec, _ []byte, atLogin bool) error {
	f.mu.Lock()
	f.atLogin = atLogin
	f.mu.Unlock()
	return nil
}

func (f *fakeNative) Start(context.Context, NativeSpec) error {
	f.mu.Lock()
	defer f.mu.Unlock()
	if f.startErr != nil {
		return f.startErr
	}
	if f.done != nil {
		select {
		case <-f.done:
		default:
			return nil
		}
	}
	ctx, cancel := context.WithCancel(context.Background())
	done := make(chan struct{})
	f.cancel, f.done = cancel, done
	go func() {
		defer close(done)
		for i := 0; i < 20; i++ {
			f.mu.Lock()
			f.launches++
			f.mu.Unlock()
			if code := runManaged(ctx, f.stateDir, f.run, f.logs); code == 0 || ctx.Err() != nil {
				return
			}
		}
		f.t.Error("the worker was relaunched without bound")
	}()
	return nil
}

func (f *fakeNative) Stop(context.Context) error {
	f.mu.Lock()
	cancel, done := f.cancel, f.done
	f.mu.Unlock()
	if cancel != nil {
		cancel()
		<-done
	}
	return nil
}

func (f *fakeNative) Uninstall(ctx context.Context) error {
	f.Stop(ctx)
	if err := removeOwned(f.DefinitionPath(false)); err != nil {
		return err
	}
	f.mu.Lock()
	f.registered, f.atLogin = false, false
	f.mu.Unlock()
	return nil
}

func (f *fakeNative) launchCount() int {
	f.mu.Lock()
	defer f.mu.Unlock()
	return f.launches
}

type nativeHarness struct {
	t       *testing.T
	dir     string
	native  *fakeNative
	manager *Manager
	out     *syncBuffer
	errOut  *syncBuffer
}

func newNativeHarness(t *testing.T, run RunFunc) *nativeHarness {
	t.Helper()
	for _, name := range []string{config.EnvSignalURL, config.EnvSignalAccount, config.EnvSignalAttachmentsDir} {
		t.Setenv(name, "")
	}
	dir := shortDir(t)
	if run == nil {
		run = fakeServer(nil)
	}
	h := &nativeHarness{t: t, dir: dir, native: newFakeNative(t, dir, run), out: &syncBuffer{}, errOut: &syncBuffer{}}
	exe, err := os.Executable()
	if err != nil {
		t.Fatal(err)
	}
	h.manager = &Manager{Dir: dir, Out: h.out, Err: h.errOut, Native: h.native, Executable: exe}
	return h
}

// run executes a CLI command line and returns its exit code and output.
func (h *nativeHarness) run(args ...string) (int, string) {
	h.t.Helper()
	cfg := loadCommand(h.t, args...)
	cfg.ReadyTimeout, cfg.StopTimeout = 5*time.Second, 5*time.Second
	h.out.reset()
	h.errOut.reset()
	code := h.manager.Run(context.Background(), cfg, nil)
	return code, h.out.String() + h.errOut.String()
}

func TestNativeInstallLifecycle(t *testing.T) {
	h := newNativeHarness(t, nil)
	// A previous standalone start with full access must not carry over to
	// the unattended service without explicit consent.
	if err := saveSettings(h.dir, config.ServiceSettings{Live: true, FullAccess: true, Bind: "127.0.0.1", Port: 0,
		MaxParallel: 4, Timeout: time.Minute, DatabaseFingerprint: config.DatabaseFingerprint(config.DefaultDatabaseURL)}); err != nil {
		t.Fatal(err)
	}
	code, out := h.run("service", "install")
	if code != ExitOK || !strings.Contains(out, "was installed as a fake user service and is running") {
		t.Fatalf("install = %d:\n%s", code, out)
	}
	if !strings.Contains(out, "Full access  disabled") || !strings.Contains(out, "pass --full-access") {
		t.Fatalf("install did not default to restricted access:\n%s", out)
	}
	if strings.Contains(out, "/login?code=") || strings.Contains(out, "code=") {
		t.Fatalf("install printed a sign-in link:\n%s", out)
	}
	reg, err := loadRegistration(h.dir)
	if err != nil || reg == nil || reg.FullAccess || reg.AtLogin || reg.Manager != "fake" {
		t.Fatalf("registration = %+v, %v", reg, err)
	}
	for _, name := range []string{registrationFile, recoveryFile, settingsFile} {
		if info, err := os.Stat(filepath.Join(h.dir, name)); err != nil || info.Mode().Perm() != 0o600 {
			t.Errorf("%s: %v %v", name, info, err)
		}
	}
	first, _ := readMetadata(h.dir)

	// Installing again with the same settings changes nothing.
	installs := h.native.installs
	code, out = h.run("service", "install")
	if code != ExitOK || !strings.Contains(out, "nothing changed") || h.native.installs != installs {
		t.Fatalf("repeated install = %d (installs %d→%d):\n%s", code, installs, h.native.installs, out)
	}
	if meta, _ := readMetadata(h.dir); meta == nil || meta.InstanceID != first.InstanceID {
		t.Fatal("repeated install restarted the service")
	}

	code, out = h.run("service", "status")
	for _, want := range []string{"Manager         fake", "Registration    Installed", "Status          running",
		"Health          Healthy", "Start at login  Disabled", "Recovery        Enabled", "Full access     disabled", "URL             http://"} {
		if !strings.Contains(out, want) {
			t.Errorf("status lacks %q:\n%s", want, out)
		}
	}
	if code != ExitOK {
		t.Fatalf("status = %d", code)
	}
	if code, out = h.run("status"); code != ExitOK || !strings.Contains(out, "Managed by   fake") {
		t.Fatalf("plain status = %d:\n%s", code, out)
	}

	// enable / disable keep the service running.
	if code, out = h.run("service", "enable"); code != ExitOK || !strings.Contains(out, "now Enabled") {
		t.Fatalf("enable = %d:\n%s", code, out)
	}
	if code, _ = h.run("service", "enable"); code != ExitOK {
		t.Fatal("repeated enable failed")
	}
	if reg, _ := loadRegistration(h.dir); !reg.AtLogin {
		t.Fatal("registration did not record login startup")
	}
	if meta, _ := readMetadata(h.dir); meta == nil || meta.InstanceID != first.InstanceID {
		t.Fatal("enable restarted the service")
	}

	// Runtime changes through start or restart are refused before
	// anything is stopped.
	code, out = h.run("restart", "--full-access")
	if code != ExitUsage || !strings.Contains(out, "service install") || !strings.Contains(out, "Nothing was stopped") {
		t.Fatalf("restart with flags = %d:\n%s", code, out)
	}
	if code, out = h.run("start", "--foreground"); code != ExitFailed || !strings.Contains(out, "compete") {
		t.Fatalf("foreground start = %d:\n%s", code, out)
	}

	// A managed restart gives a new instance with the same restricted access.
	if code, out = h.run("restart"); code != ExitOK {
		t.Fatalf("restart = %d:\n%s", code, out)
	}
	second, _ := readMetadata(h.dir)
	if second == nil || second.InstanceID == first.InstanceID || second.FullAccess {
		t.Fatalf("after restart: %+v", second)
	}

	// stop keeps it stopped: the manager does not respawn it.
	launches := h.native.launchCount()
	if code, out = h.run("stop"); code != ExitOK || !strings.Contains(out, "will not restart it") {
		t.Fatalf("stop = %d:\n%s", code, out)
	}
	time.Sleep(200 * time.Millisecond)
	if state, _ := h.native.Inspect(context.Background()); state.Active || h.native.launchCount() != launches {
		t.Fatalf("respawned after stop: %+v", state)
	}
	if code, _ = h.run("service", "status"); code != ExitStopped {
		t.Fatalf("status when stopped = %d", code)
	}
	if code, out = h.run("start"); code != ExitOK || !strings.Contains(out, "started successfully under fake") {
		t.Fatalf("start = %d:\n%s", code, out)
	}

	// An explicit update to full access is shown and recorded.
	if code, out = h.run("service", "install", "--full-access"); code != ExitOK || !strings.Contains(out, "Full access changes from disabled to ENABLED") {
		t.Fatalf("update = %d:\n%s", code, out)
	}
	if reg, _ := loadRegistration(h.dir); !reg.FullAccess || !reg.AtLogin {
		t.Fatalf("update lost settings: %+v", reg)
	}
	// Omitted choices are kept on the next update.
	if code, out = h.run("service", "install", "-max-parallel", "2"); code != ExitOK {
		t.Fatalf("update = %d:\n%s", code, out)
	}
	if reg, _ := loadRegistration(h.dir); !reg.FullAccess || !reg.AtLogin {
		t.Fatalf("update dropped consent or login choice: %+v", reg)
	}

	// Uninstall stops, removes the registration and keeps the settings.
	os.WriteFile(filepath.Join(h.dir, secretsFile), []byte(`{"schemaVersion":1}`), 0o600)
	if code, out = h.run("service", "uninstall"); code != ExitOK || !strings.Contains(out, "was removed from fake") {
		t.Fatalf("uninstall = %d:\n%s", code, out)
	}
	if running, _ := isLocked(filepath.Join(h.dir, lockFile)); running {
		t.Fatal("uninstall left the instance running")
	}
	for _, name := range []string{registrationFile, recoveryFile} {
		if _, err := os.Stat(filepath.Join(h.dir, name)); !os.IsNotExist(err) {
			t.Errorf("%s kept: %v", name, err)
		}
	}
	for _, name := range []string{settingsFile, secretsFile, filepath.Join(logsDir, logFile)} {
		if _, err := os.Stat(filepath.Join(h.dir, name)); err != nil {
			t.Errorf("%s removed: %v", name, err)
		}
	}
	if code, out = h.run("service", "uninstall"); code != ExitOK || !strings.Contains(out, "not installed") {
		t.Fatalf("repeated uninstall = %d:\n%s", code, out)
	}
	if code, _ = h.run("service", "status"); code != ExitStopped {
		t.Fatalf("status after uninstall = %d", code)
	}
	if code, out = h.run("service", "disable"); code != ExitUsage {
		t.Fatalf("disable when not installed = %d:\n%s", code, out)
	}
}

// Credentials come only from managed-secrets.json and never appear in the
// definition, the registration, the output or the logs.
func TestNativeInstallKeepsSecretsPrivate(t *testing.T) {
	seen := make(chan config.Config, 4)
	h := newNativeHarness(t, fakeServer(seen))
	t.Setenv(config.EnvAuthToken, "ambient-token-value")
	secrets := `{"schemaVersion":1,"authToken":"managed-token-canary","databaseUrl":"postgres://runner:pw-canary@db/rf"}`
	if err := os.WriteFile(filepath.Join(h.dir, secretsFile), []byte(secrets), 0o600); err != nil {
		t.Fatal(err)
	}
	code, out := h.run("service", "install", "-live=false")
	if code != ExitOK {
		t.Fatalf("install = %d:\n%s", code, out)
	}
	cfg := <-seen
	if cfg.AuthToken != "managed-token-canary" || cfg.Database != "postgres://runner:pw-canary@db/rf" || !cfg.Managed || cfg.Live {
		t.Fatalf("worker config = token %q db %q managed %v", cfg.AuthToken, cfg.Database, cfg.Managed)
	}
	if strings.Contains(out, "Sign in") || strings.Contains(out, "code=") {
		t.Fatalf("output offers a local sign-in link for a token-protected service:\n%s", out)
	}
	files := []string{h.native.DefinitionPath(false), filepath.Join(h.dir, registrationFile), filepath.Join(h.dir, settingsFile),
		filepath.Join(h.dir, recoveryFile), filepath.Join(h.dir, metadataFile), filepath.Join(h.dir, logsDir, logFile)}
	for _, path := range files {
		data, _ := os.ReadFile(path)
		for _, canary := range []string{"managed-token-canary", "pw-canary", "ambient-token-value"} {
			if bytes.Contains(data, []byte(canary)) {
				t.Errorf("%s contains %q", path, canary)
			}
		}
	}
	for _, canary := range []string{"managed-token-canary", "pw-canary", "ambient-token-value"} {
		if strings.Contains(out, canary) {
			t.Errorf("output contains %q", canary)
		}
	}

	// Removing the token from the secrets file is refused before the
	// healthy service is stopped.
	os.WriteFile(filepath.Join(h.dir, secretsFile), []byte(`{"schemaVersion":1,"databaseUrl":"postgres://runner:pw-canary@db/rf"}`), 0o600)
	before, _ := readMetadata(h.dir)
	if code, out = h.run("restart"); code != ExitUsage || !strings.Contains(out, "authToken") {
		t.Fatalf("restart without token = %d:\n%s", code, out)
	}
	if after, _ := readMetadata(h.dir); after == nil || after.InstanceID != before.InstanceID {
		t.Fatal("the service was stopped although the restart was refused")
	}
}

func TestNativeInstallRefusals(t *testing.T) {
	h := newNativeHarness(t, nil)
	// A standalone instance is never taken over.
	ready, _, _ := startInstance(t, h.dir, config.Config{Live: true})
	if m := <-ready; !m.OK {
		t.Fatalf("ready = %+v", m)
	}
	code, out := h.run("service", "install")
	if code != ExitFailed || !strings.Contains(out, "will not take it over") {
		t.Fatalf("install over standalone = %d:\n%s", code, out)
	}
	if _, err := os.Stat(filepath.Join(h.dir, registrationFile)); !os.IsNotExist(err) {
		t.Fatal("a refused install left a registration")
	}

	// Integration settings the managed service could not reproduce.
	h2 := newNativeHarness(t, nil)
	t.Setenv(config.EnvSignalURL, "http://127.0.0.1:8080")
	if code, out = h2.run("service", "install"); code != ExitUsage || !strings.Contains(out, config.EnvSignalURL) {
		t.Fatalf("install with Signal env = %d:\n%s", code, out)
	}
	t.Setenv(config.EnvSignalURL, "")

	// Full access on a LAN address needs a token in the secrets file.
	if code, out = h2.run("service", "install", "-bind", "0.0.0.0", "--full-access"); code != ExitUsage || !strings.Contains(out, "auth token") {
		t.Fatalf("exposed install = %d:\n%s", code, out)
	}

	// Insecure secrets file.
	os.WriteFile(filepath.Join(h2.dir, secretsFile), []byte(`{"schemaVersion":1}`), 0o644)
	os.Chmod(filepath.Join(h2.dir, secretsFile), 0o644)
	if code, out = h2.run("service", "install"); code != ExitUsage || !strings.Contains(out, "chmod 600") {
		t.Fatalf("install with readable secrets = %d:\n%s", code, out)
	}
	os.Remove(filepath.Join(h2.dir, secretsFile))

	// A foreign definition is never overwritten.
	os.MkdirAll(h2.native.defDir, 0o700)
	os.WriteFile(h2.native.DefinitionPath(false), []byte("someone else's job\n"), 0o600)
	if code, out = h2.run("service", "install"); code != ExitFailed || !strings.Contains(out, "not written by RunFoundry") {
		t.Fatalf("install over foreign definition = %d:\n%s", code, out)
	}
	if code, out = h2.run("service", "uninstall"); code != ExitFailed {
		t.Fatalf("uninstall of foreign definition = %d:\n%s", code, out)
	}
	if data, _ := os.ReadFile(h2.native.DefinitionPath(false)); string(data) != "someone else's job\n" {
		t.Fatal("foreign definition changed")
	}
}

// A failed update restores the previous registration, settings and
// running service.
func TestNativeInstallRollback(t *testing.T) {
	h := newNativeHarness(t, nil)
	if code, out := h.run("service", "install"); code != ExitOK {
		t.Fatalf("install = %d:\n%s", code, out)
	}
	settingsBefore, _ := os.ReadFile(filepath.Join(h.dir, settingsFile))
	definitionBefore, _ := os.ReadFile(h.native.DefinitionPath(false))

	// The updated configuration cannot serve (its port is taken); the
	// previous one still can.
	failing := func(ctx context.Context, cfg config.Config, in io.Reader, out io.Writer) error {
		if cfg.Port == 1 {
			return errors.New("port in use")
		}
		return fakeServer(nil)(ctx, cfg, in, out)
	}
	h.native.mu.Lock()
	h.native.run = failing
	h.native.mu.Unlock()
	code, out := h.run("service", "install", "-port", "1", "-max-parallel", "3")
	if code != ExitFailed || !strings.Contains(out, "previous state was restored") {
		t.Fatalf("failed update = %d:\n%s", code, out)
	}
	if settings, _ := os.ReadFile(filepath.Join(h.dir, settingsFile)); !bytes.Equal(settings, settingsBefore) {
		t.Fatalf("settings not restored:\n%s", settings)
	}
	if definition, _ := os.ReadFile(h.native.DefinitionPath(false)); !bytes.Equal(definition, definitionBefore) {
		t.Fatal("definition not restored")
	}
	if interruptedOperation(h.dir) != nil {
		t.Fatal("operation marker left after a successful rollback")
	}
	if code, out := h.run("service", "status"); code != ExitOK {
		t.Fatalf("the previous service is not running again: %d\n%s", code, out)
	}

	// A first install that fails leaves nothing registered.
	h2 := newNativeHarness(t, nil)
	h2.native.startErr = errors.New("unit failed to start")
	code, out = h2.run("service", "install")
	if code != ExitFailed || !strings.Contains(out, "unit failed to start") {
		t.Fatalf("failed install = %d:\n%s", code, out)
	}
	if _, err := os.Stat(filepath.Join(h2.dir, registrationFile)); !os.IsNotExist(err) {
		t.Fatal("registration left after a failed first install")
	}
	if _, err := os.Stat(h2.native.DefinitionPath(false)); !os.IsNotExist(err) {
		t.Fatal("definition left after a failed first install")
	}
}

// Repeated failures suspend recovery instead of looping, and an explicit
// start resumes it.
func TestNativeRecoveryIsBounded(t *testing.T) {
	var mu sync.Mutex
	fail := true
	run := func(ctx context.Context, cfg config.Config, in io.Reader, out io.Writer) error {
		mu.Lock()
		failing := fail
		mu.Unlock()
		if failing {
			return errors.New("database unavailable")
		}
		return fakeServer(nil)(ctx, cfg, in, out)
	}
	h := newNativeHarness(t, run)
	code, out := h.run("service", "install")
	if code != ExitFailed || !strings.Contains(out, "stopped recovering") {
		t.Fatalf("install with a failing worker = %d:\n%s", code, out)
	}
	// The failing install rolled back; reproduce the loop on a registered
	// service by installing a working one first.
	mu.Lock()
	fail = false
	mu.Unlock()
	if code, out = h.run("service", "install"); code != ExitOK {
		t.Fatalf("install = %d:\n%s", code, out)
	}
	h.run("stop")
	mu.Lock()
	fail = true
	mu.Unlock()
	h.native.mu.Lock()
	h.native.launches = 0
	h.native.mu.Unlock()
	h.native.Start(context.Background(), NativeSpec{})
	<-h.native.done
	rec := loadRecovery(h.dir)
	if !rec.Suspended || rec.Failures != maxFailures || h.native.launchCount() != maxFailures {
		t.Fatalf("recovery = %+v after %d launches", rec, h.native.launchCount())
	}
	code, out = h.run("service", "status")
	if code != ExitStopped || !strings.Contains(out, "Suspended: RunFoundry failed 5 times in a row") {
		t.Fatalf("status = %d:\n%s", code, out)
	}
	mu.Lock()
	fail = false
	mu.Unlock()
	if code, out = h.run("start"); code != ExitOK {
		t.Fatalf("start after suspension = %d:\n%s", code, out)
	}
	if rec := loadRecovery(h.dir); rec.Suspended || rec.Failures != 0 || !rec.Running {
		t.Fatalf("recovery after start = %+v", rec)
	}
}

func TestWorkerCountsUncleanExit(t *testing.T) {
	dir := shortDir(t)
	logs, err := OpenLog(filepath.Join(dir, logsDir, logFile), MaxLogBytes, KeptLogFiles)
	if err != nil {
		t.Fatal(err)
	}
	defer logs.Close()
	// Without a registration the worker refuses to run and does not loop.
	if code := runManaged(context.Background(), dir, fakeServer(nil), logs); code != exitWorkerSuspended {
		t.Fatalf("code = %d", code)
	}
	if rec := loadRecovery(dir); !rec.Suspended || !strings.Contains(rec.Reason, "no native registration") {
		t.Fatalf("recovery = %+v", rec)
	}

	saveRegistration(dir, Registration{Manager: "fake", Label: "x", Live: true})
	saveSettings(dir, config.ServiceSettings{Live: true, Bind: "127.0.0.1", MaxParallel: 1, Timeout: time.Minute})
	// The previous worker was killed while running.
	saveRecovery(dir, recoveryState{Running: true, Failures: 1})
	ctx, cancel := context.WithCancel(context.Background())
	done := make(chan int, 1)
	go func() { done <- runManaged(ctx, dir, fakeServer(nil), logs) }()
	deadline := time.Now().Add(5 * time.Second)
	for {
		if meta, _ := readMetadata(dir); meta != nil && meta.State == StateRunning {
			break
		}
		if time.Now().After(deadline) {
			t.Fatal("worker not ready")
		}
		time.Sleep(20 * time.Millisecond)
	}
	if rec := loadRecovery(dir); rec.Failures != 2 || !rec.Running {
		t.Fatalf("recovery while running = %+v", rec)
	}
	cancel()
	if code := <-done; code != exitWorkerOK {
		t.Fatalf("graceful stop code = %d", code)
	}
	if rec := loadRecovery(dir); rec.Running {
		t.Fatalf("recovery after clean exit = %+v", rec)
	}

	// A settings file widened behind the registration's back is refused.
	saveSettings(dir, config.ServiceSettings{Live: true, FullAccess: true, Bind: "127.0.0.1", MaxParallel: 1, Timeout: time.Minute})
	resetRecovery(dir)
	if code := runManaged(context.Background(), dir, fakeServer(nil), logs); code != exitWorkerSuspended {
		t.Fatalf("code = %d", code)
	}
	if rec := loadRecovery(dir); !rec.Suspended || !strings.Contains(rec.Reason, "differ from the installed service") {
		t.Fatalf("recovery = %+v", rec)
	}
}

func TestWorkerYieldsToStandaloneInstance(t *testing.T) {
	dir := shortDir(t)
	logs, _ := OpenLog(filepath.Join(dir, logsDir, logFile), MaxLogBytes, KeptLogFiles)
	defer logs.Close()
	ready, _, _ := startInstance(t, dir, config.Config{Live: true})
	if m := <-ready; !m.OK {
		t.Fatalf("ready = %+v", m)
	}
	saveRegistration(dir, Registration{Manager: "fake", Label: "x", Live: true})
	saveSettings(dir, config.ServiceSettings{Live: true, Bind: "127.0.0.1", MaxParallel: 1, Timeout: time.Minute})
	if code := runManaged(context.Background(), dir, fakeServer(nil), logs); code != exitWorkerSuspended {
		t.Fatalf("code = %d", code)
	}
	if rec := loadRecovery(dir); !rec.Suspended || !strings.Contains(rec.Reason, "another RunFoundry instance") {
		t.Fatalf("recovery = %+v", rec)
	}
}

// Concurrent lifecycle commands serialize on the lifecycle lock: exactly one
// instance and one registration result.
func TestNativeConcurrentCommands(t *testing.T) {
	h := newNativeHarness(t, nil)
	if code, out := h.run("service", "install"); code != ExitOK {
		t.Fatalf("install = %d:\n%s", code, out)
	}
	var wg sync.WaitGroup
	codes := make(chan int, 8)
	for i := 0; i < 8; i++ {
		cfg := loadCommand(t, [][]string{{"start"}, {"restart"}, {"service", "install"}, {"start"}}[i%4]...)
		wg.Add(1)
		go func() {
			defer wg.Done()
			cfg.ReadyTimeout, cfg.StopTimeout = 10*time.Second, 10*time.Second
			manager := &Manager{Dir: h.dir, Out: io.Discard, Err: io.Discard, Native: h.native, Executable: h.manager.Executable}
			codes <- manager.Run(context.Background(), cfg, nil)
		}()
	}
	wg.Wait()
	close(codes)
	for code := range codes {
		if code != ExitOK {
			t.Errorf("concurrent command exit %d", code)
		}
	}
	if code, out := h.run("service", "status"); code != ExitOK {
		t.Fatalf("status = %d:\n%s", code, out)
	}
}
