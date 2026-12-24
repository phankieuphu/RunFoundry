package config

import (
	"errors"
	"flag"
	"io"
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
