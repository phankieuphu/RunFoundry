package config

import (
	"errors"
	"flag"
	"fmt"
	"io"
	"strings"
	"testing"
	"time"
)

func TestSignalEnvironment(t *testing.T) {
	clearServiceEnv(t)
	t.Setenv(EnvSignalURL, "  http://127.0.0.1:8080 ")
	t.Setenv(EnvSignalAccount, " +15551234567 ")
	cfg, err := Load("server", nil, io.Discard)
	if err != nil {
		t.Fatal(err)
	}
	if cfg.SignalURL != "http://127.0.0.1:8080" || cfg.SignalAccount != "+15551234567" {
		t.Fatalf("cfg = %q %q", cfg.SignalURL, cfg.SignalAccount)
	}
	// Missing or malformed Signal settings never stop the app from starting.
	t.Setenv(EnvSignalURL, "not a url")
	t.Setenv(EnvSignalAccount, "")
	if _, err := Load("server", nil, io.Discard); err != nil {
		t.Fatalf("malformed Signal URL failed startup: %v", err)
	}
}

func load(t *testing.T, args ...string) (Config, error) {
	t.Helper()
	return Load("runfoundry", args, io.Discard)
}

func clearServiceEnv(t *testing.T) {
	t.Helper()
	t.Setenv(EnvLive, "")
	t.Setenv(EnvFullAccess, "")
}

// TestCommandTable covers the command table of the CLI.
func TestCommandTable(t *testing.T) {
	clearServiceEnv(t)
	tests := []struct {
		args       []string
		command    string
		foreground bool
		live, full bool
	}{
		{nil, CommandStart, false, true, true},
		{[]string{"start"}, CommandStart, false, true, true},
		{[]string{"-live", "-full-access"}, CommandStart, false, true, true},
		{[]string{"start", "--foreground"}, CommandStart, true, true, true},
		{[]string{"start", "--no-full-access"}, CommandStart, false, true, false},
		{[]string{"start", "-full-access=false"}, CommandStart, false, true, false},
		{[]string{"start", "-full-access=false", "--no-full-access"}, CommandStart, false, true, false},
		{[]string{"start", "-live=false"}, CommandStart, false, false, false},
		{[]string{"restart", "--no-full-access"}, CommandRestart, false, true, false},
		{[]string{"-provider", "claude"}, CommandProvider, false, true, false},
		{[]string{"-provider", "claude", "-full-access"}, CommandProvider, false, true, true},
		{[]string{"-check-providers"}, CommandCheckProviders, false, true, false},
		{[]string{"stop"}, CommandStop, false, false, false},
		{[]string{"status"}, CommandStatus, false, false, false},
		{[]string{"logs"}, CommandLogs, false, false, false},
	}
	for _, test := range tests {
		cfg, err := load(t, test.args...)
		if err != nil {
			t.Fatalf("%v: %v", test.args, err)
		}
		if cfg.Command != test.command || cfg.Foreground != test.foreground || cfg.Live != test.live || cfg.FullAccess != test.full {
			t.Errorf("%v: got command=%s foreground=%v live=%v full=%v", test.args, cfg.Command, cfg.Foreground, cfg.Live, cfg.FullAccess)
		}
	}
}

func TestExistingFlagsKept(t *testing.T) {
	clearServiceEnv(t)
	cfg, err := load(t, "-db", "postgres://x", "-timeout", "5m", "-workflows", "./w", "-bind", "0.0.0.0",
		"-auth-token", "tok", "-max-parallel", "2", "-port", "0")
	if err != nil {
		t.Fatal(err)
	}
	if cfg.Database != "postgres://x" || cfg.Timeout != 5*time.Minute || cfg.WorkflowsDir != "./w" || cfg.Bind != "0.0.0.0" ||
		cfg.AuthToken != "tok" || cfg.MaxParallel != 2 || cfg.Port != 0 {
		t.Fatalf("cfg = %+v", cfg)
	}
}

func TestLogsFlags(t *testing.T) {
	cfg, err := load(t, "logs", "--follow", "-n", "20")
	if err != nil || !cfg.Follow || cfg.LogLines != 20 {
		t.Fatalf("cfg = %+v, err = %v", cfg, err)
	}
	if cfg, _ := load(t, "logs"); cfg.LogLines != DefaultLogLines || cfg.Follow {
		t.Fatalf("defaults = %+v", cfg)
	}
}

func TestInvalidCombinations(t *testing.T) {
	clearServiceEnv(t)
	for _, args := range [][]string{
		{"start", "-full-access", "--no-full-access"},
		{"start", "-live=false", "-full-access"},
		{"start", "-provider", "claude"},
		{"stop", "-live"},
		{"restart", "--foreground"},
		{"-provider", "claude", "-check-providers"},
		{"frobnicate"},
		{"start", "extra"},
		{"start", "-port", "70000"},
		{"logs", "-n", "-1"},
	} {
		if _, err := load(t, args...); !errors.Is(err, ErrUsage) {
			t.Errorf("%v: err = %v, want ErrUsage", args, err)
		}
	}
	if _, err := load(t, "--help"); !errors.Is(err, flag.ErrHelp) {
		t.Errorf("--help: %v", err)
	}
	if _, err := load(t, "help"); !errors.Is(err, flag.ErrHelp) {
		t.Errorf("help: %v", err)
	}
}

func TestEnvironmentPrecedence(t *testing.T) {
	t.Setenv(EnvFullAccess, "false")
	t.Setenv(EnvLive, "")
	cfg, err := load(t, "start")
	if err != nil || cfg.FullAccess || !cfg.Live {
		t.Fatalf("env opt-out ignored: %+v %v", cfg, err)
	}
	// A flag beats the environment.
	if cfg, err = load(t, "start", "-full-access"); err != nil || !cfg.FullAccess {
		t.Fatalf("flag did not win: %+v %v", cfg, err)
	}
	// The environment beats previous settings.
	cfg, _ = load(t, "restart")
	if err := cfg.ApplySettings(&ServiceSettings{Live: true, FullAccess: true}); err != nil || cfg.FullAccess {
		t.Fatalf("settings beat env: %+v %v", cfg.Settings(), err)
	}
	t.Setenv(EnvLive, "false")
	t.Setenv(EnvFullAccess, "")
	if cfg, err = load(t); err != nil || cfg.Live || cfg.FullAccess {
		t.Fatalf("RUNFOUNDRY_LIVE=false: %+v %v", cfg, err)
	}
	t.Setenv(EnvLive, "maybe")
	if _, err = load(t); !errors.Is(err, ErrUsage) {
		t.Fatalf("invalid env accepted: %v", err)
	}
}

func TestApplySettingsKeepsOptOut(t *testing.T) {
	clearServiceEnv(t)
	previous := &ServiceSettings{Live: true, FullAccess: false, Bind: "127.0.0.1", Port: 7400, MaxParallel: 2, Timeout: time.Minute}
	cfg, _ := load(t, "restart")
	if err := cfg.ApplySettings(previous); err != nil {
		t.Fatal(err)
	}
	if cfg.FullAccess || !cfg.Live || cfg.Port != 7400 || cfg.MaxParallel != 2 || cfg.Timeout != time.Minute {
		t.Fatalf("restart lost settings: %+v", cfg.Settings())
	}
	// Explicit flags override the previous settings.
	cfg, _ = load(t, "restart", "-full-access", "-port", "7500")
	if err := cfg.ApplySettings(previous); err != nil {
		t.Fatal(err)
	}
	if !cfg.FullAccess || cfg.Port != 7500 {
		t.Fatalf("explicit flags lost: %+v", cfg.Settings())
	}
	// Going back to live from a demo start keeps full access off unless asked.
	cfg, _ = load(t, "start", "-live")
	if err := cfg.ApplySettings(&ServiceSettings{Live: false, FullAccess: false, MaxParallel: 4, Timeout: time.Minute}); err != nil {
		t.Fatal(err)
	}
	if !cfg.Live || cfg.FullAccess {
		t.Fatalf("got %+v", cfg.Settings())
	}
	// Demo mode from earlier settings turns default full access off.
	cfg, _ = load(t, "start")
	if err := cfg.ApplySettings(&ServiceSettings{Live: false, FullAccess: true}); err != nil || cfg.FullAccess {
		t.Fatalf("demo with full access: %+v %v", cfg.Settings(), err)
	}
	// Other commands ignore settings.
	cfg, _ = load(t, "status")
	if err := cfg.ApplySettings(previous); err != nil || cfg.Port != 0 {
		t.Fatalf("status applied settings: %+v %v", cfg, err)
	}
}

func TestCheckExposure(t *testing.T) {
	if err := CheckExposure("0.0.0.0", true, true, ""); err == nil {
		t.Fatal("full access on 0.0.0.0 without a token was allowed")
	}
	for _, ok := range []struct {
		bind       string
		live, full bool
		token      string
	}{
		{"0.0.0.0", true, true, "secret"},
		{"0.0.0.0", true, false, ""},
		{"127.0.0.1", true, true, ""},
		{"localhost", true, true, ""},
		{"::1", true, true, ""},
		{"", true, true, ""},
	} {
		if err := CheckExposure(ok.bind, ok.live, ok.full, ok.token); err != nil {
			t.Errorf("%+v: %v", ok, err)
		}
	}
}

// Credentials are never saved, so a restart must not quietly drop the auth
// token or switch databases.
func TestApplySettingsKeepsCredentialRequirements(t *testing.T) {
	clearServiceEnv(t)
	t.Setenv(EnvAuthToken, "")
	t.Setenv("RUNFOUNDRY_DATABASE_URL", "")
	t.Setenv("DATABASE_URL", "")
	started, _ := load(t, "start", "-auth-token", "s3cret", "-db", "postgres://u:pw@db1/rf")
	previous := started.Settings()
	if !previous.AuthRequired || previous.DatabaseFingerprint == "" {
		t.Fatalf("settings = %+v", previous)
	}
	data := fmt.Sprintf("%+v", previous)
	if strings.Contains(data, "s3cret") || strings.Contains(data, "pw@") || strings.Contains(data, "db1") {
		t.Fatalf("settings hold a secret: %s", data)
	}

	cfg, _ := load(t, "restart")
	if err := cfg.ApplySettings(&previous); err == nil || !strings.Contains(err.Error(), "auth token") {
		t.Fatalf("restart without the token = %v", err)
	}
	cfg, _ = load(t, "restart", "-auth-token", "s3cret")
	if err := cfg.ApplySettings(&previous); err == nil || !strings.Contains(err.Error(), "different database") {
		t.Fatalf("restart on another database = %v", err)
	}
	cfg, _ = load(t, "restart", "-auth-token", "s3cret", "-db", "postgres://u:pw@db1/rf")
	if err := cfg.ApplySettings(&previous); err != nil {
		t.Fatalf("restart with the same credentials = %v", err)
	}
	t.Setenv(EnvAuthToken, "s3cret")
	t.Setenv("RUNFOUNDRY_DATABASE_URL", "postgres://u:pw@db1/rf")
	cfg, _ = load(t, "restart")
	if err := cfg.ApplySettings(&previous); err != nil {
		t.Fatalf("restart with credentials from the environment = %v", err)
	}
	t.Setenv(EnvAuthToken, "")
	t.Setenv("RUNFOUNDRY_DATABASE_URL", "")
	// Dropping the token or choosing another database must be explicit.
	cfg, _ = load(t, "restart", "-auth-token", "", "-db", "postgres://localhost/other")
	if err := cfg.ApplySettings(&previous); err != nil {
		t.Fatalf("explicit opt-out = %v", err)
	}
}

func TestServiceCommands(t *testing.T) {
	clearServiceEnv(t)
	for _, action := range []string{ServiceInstall, ServiceUninstall, ServiceEnable, ServiceDisable, ServiceStatus, ServiceRun} {
		cfg, err := load(t, "service", action)
		if err != nil {
			t.Fatalf("service %s: %v", action, err)
		}
		if cfg.Command != CommandService || cfg.ServiceAction != action {
			t.Fatalf("service %s = %s %s", action, cfg.Command, cfg.ServiceAction)
		}
	}
	for _, args := range [][]string{
		{"service"},
		{"service", "bogus"},
		{"service", "status", "-live"},
		{"service", "enable", "extra"},
		{"service", "install", "--at-login", "--no-at-login"},
		{"service", "install", "-full-access", "--no-full-access"},
		{"service", "install", "-live=false", "-full-access"},
		// Credentials are never flags of install.
		{"service", "install", "-auth-token", "secret-value"},
		{"service", "install", "-db", "postgres://u:p@h/db"},
		{"service", "install", "-port", "70000"},
	} {
		if _, err := load(t, args...); !errors.Is(err, ErrUsage) {
			t.Errorf("%v: err = %v, want ErrUsage", args, err)
		}
	}
	var out strings.Builder
	if _, err := Load("runfoundry", []string{"service", "--help"}, &out); !errors.Is(err, flag.ErrHelp) || !strings.Contains(out.String(), "service install") {
		t.Fatalf("service --help = %v:\n%s", err, out.String())
	}
	if strings.Contains(usageText, "runfoundry service run") {
		t.Fatal("the internal worker action is listed in the usage text")
	}
}

// A managed installation never takes access or credentials from the
// environment, and defaults to restricted access.
func TestServiceInstallIgnoresEnvironment(t *testing.T) {
	t.Setenv(EnvLive, "false")
	t.Setenv(EnvFullAccess, "true")
	t.Setenv(EnvAuthToken, "ambient-token")
	t.Setenv("DATABASE_URL", "postgres://u:ambient@h/db")
	cfg, err := load(t, "service", "install")
	if err != nil {
		t.Fatal(err)
	}
	if !cfg.Managed || !cfg.Live || cfg.FullAccess || cfg.Explicit("full-access") || cfg.Explicit("at-login") || cfg.AtLogin {
		t.Fatalf("cfg = %+v", cfg)
	}
	if cfg.EffectiveAuthToken() != "" || cfg.EffectiveDatabase() != DefaultDatabaseURL {
		t.Fatalf("managed config read ambient secrets: %q %q", cfg.EffectiveAuthToken(), cfg.EffectiveDatabase())
	}
	cfg, err = load(t, "service", "install", "--at-login", "--full-access", "-port", "0")
	if err != nil {
		t.Fatal(err)
	}
	if !cfg.AtLogin || !cfg.Explicit("at-login") || !cfg.FullAccess || !cfg.Explicit("full-access") || cfg.Port != 0 {
		t.Fatalf("cfg = %+v", cfg)
	}
	cfg, err = load(t, "service", "install", "--no-at-login", "--no-full-access")
	if err != nil {
		t.Fatal(err)
	}
	if cfg.AtLogin || !cfg.Explicit("at-login") || cfg.FullAccess || !cfg.Explicit("full-access") {
		t.Fatalf("cfg = %+v", cfg)
	}
}

func TestManagedApplySettings(t *testing.T) {
	clearServiceEnv(t)
	cfg, err := load(t, "service", "install")
	if err != nil {
		t.Fatal(err)
	}
	previous := &ServiceSettings{Live: true, FullAccess: true, Port: 9000, MaxParallel: 2, Timeout: time.Minute, AuthRequired: true}
	if err := cfg.ApplySettings(previous); err == nil || !strings.Contains(err.Error(), ManagedSecretsFile) {
		t.Fatalf("missing managed token: %v", err)
	}
	cfg.AuthToken = "from-secrets-file"
	if err := cfg.ApplySettings(previous); err != nil {
		t.Fatal(err)
	}
	if cfg.Port != 9000 || cfg.MaxParallel != 2 || !cfg.FullAccess {
		t.Fatalf("settings not reused: %+v", cfg)
	}
	previous.DatabaseFingerprint = DatabaseFingerprint("postgres://elsewhere/db")
	if err := cfg.ApplySettings(previous); err == nil || !strings.Contains(err.Error(), "databaseUrl") {
		t.Fatalf("changed database: %v", err)
	}
}

func TestUpdateCommand(t *testing.T) {
	cfg, err := load(t, "update")
	if err != nil {
		t.Fatal(err)
	}
	if cfg.Command != CommandUpdate || cfg.UpdateCheck || cfg.UpdateForce || cfg.UpdateNoRestart || cfg.UpdateVersion != "" {
		t.Fatalf("defaults = %+v", cfg)
	}
	cfg, err = load(t, "update", "--check", "--version", "v1.2.0", "--force", "--no-restart", "-stop-timeout", "10s", "-ready-timeout", "20s")
	if err != nil {
		t.Fatal(err)
	}
	if !cfg.UpdateCheck || cfg.UpdateVersion != "v1.2.0" || !cfg.UpdateForce || !cfg.UpdateNoRestart || cfg.StopTimeout != 10*time.Second || cfg.ReadyTimeout != 20*time.Second {
		t.Fatalf("flags = %+v", cfg)
	}
	if _, err := load(t, "update", "extra"); !errors.Is(err, ErrUsage) {
		t.Fatalf("extra arg err = %v, want ErrUsage", err)
	}
	if _, err := load(t, "update", "-live"); !errors.Is(err, ErrUsage) {
		t.Fatalf("server flag err = %v, want ErrUsage", err)
	}
}
