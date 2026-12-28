package config

import (
	"io"
	"testing"
)

func TestAuthModeFlagEnvAndSettings(t *testing.T) {
	t.Setenv(EnvAuthMode, "")
	cfg, err := Load("runfoundry", []string{"start", "-auth-mode", "multi_user"}, io.Discard)
	if err != nil || cfg.AuthMode != AuthModeMultiUser {
		t.Fatalf("flag: %+v %v", cfg.AuthMode, err)
	}
	if _, err := Load("runfoundry", []string{"start", "-auth-mode", "everyone"}, io.Discard); err == nil {
		t.Fatal("unknown mode accepted")
	}
	t.Setenv(EnvAuthMode, "multi_user")
	if cfg, _ := Load("runfoundry", []string{"start"}, io.Discard); cfg.AuthMode != AuthModeMultiUser || !cfg.Explicit("auth-mode") {
		t.Fatalf("env: %q", cfg.AuthMode)
	}
	// A restart without the setting keeps multi-user mode.
	t.Setenv(EnvAuthMode, "")
	restart, _ := Load("runfoundry", []string{"restart"}, io.Discard)
	previous := cfg.Settings()
	previous.AuthMode = AuthModeMultiUser
	if err := restart.ApplySettings(&previous); err != nil || restart.AuthMode != AuthModeMultiUser {
		t.Fatalf("restart: %q %v", restart.AuthMode, err)
	}
}

func TestResolvedAuthMode(t *testing.T) {
	cases := []struct {
		mode, token, want string
		fails             bool
	}{
		{"", "", AuthModeLocal, false},
		{"", "t", AuthModeSharedToken, false},
		{AuthModeLocal, "t", "", true},
		{AuthModeSharedToken, "", "", true},
		{AuthModeMultiUser, "t", AuthModeMultiUser, false},
		{"other", "", "", true},
	}
	for _, c := range cases {
		got, err := Config{AuthMode: c.mode}.ResolvedAuthMode(c.token)
		if got != c.want || (err != nil) != c.fails {
			t.Errorf("%q/%q: %q %v", c.mode, c.token, got, err)
		}
	}
}

func TestUsersCommand(t *testing.T) {
	cfg, err := Load("runfoundry", []string{"users", "bootstrap-admin", "-username", "root", "-display-name", "Root", "-live=false"}, io.Discard)
	if err != nil || cfg.Command != CommandUsers || cfg.UsersAction != UsersBootstrapAdmin || cfg.Username != "root" || cfg.DisplayName != "Root" || cfg.Live {
		t.Fatalf("bootstrap: %+v %v", cfg, err)
	}
	if _, err := Load("runfoundry", []string{"users", "bootstrap-admin"}, io.Discard); err == nil {
		t.Fatal("missing username accepted")
	}
	if _, err := Load("runfoundry", []string{"users", "delete-everyone"}, io.Discard); err == nil {
		t.Fatal("unknown action accepted")
	}
	if cfg, err := Load("runfoundry", []string{"users", "recover-admin", "-username", "x"}, io.Discard); err != nil || cfg.UsersAction != UsersRecoverAdmin {
		t.Fatalf("recover: %v", err)
	}
}
