package config

import (
	"io"
	"testing"
)

func TestSignalEnvironment(t *testing.T) {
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
