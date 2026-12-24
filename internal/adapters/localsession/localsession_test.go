package localsession

import (
	"os"
	"path/filepath"
	"testing"
	"time"
)

func TestKeyFileIsPrivateAndStable(t *testing.T) {
	path := filepath.Join(t.TempDir(), "sub", "local-session.key")
	key, err := LoadOrCreateKey(path)
	if err != nil {
		t.Fatal(err)
	}
	info, err := os.Stat(path)
	if err != nil || info.Mode().Perm() != 0o600 {
		t.Fatalf("mode = %v %v", info.Mode(), err)
	}
	again, err := LoadOrCreateKey(path)
	if err != nil || string(again) != string(key) {
		t.Fatalf("key changed: %v", err)
	}
	if err := os.Chmod(path, 0o644); err != nil {
		t.Fatal(err)
	}
	if _, err := LoadKey(path); err == nil {
		t.Fatal("accepted a key others can read")
	}
}

func TestLoginCodes(t *testing.T) {
	key, other := []byte("0123456789abcdef0123456789abcdef"), []byte("fedcba9876543210fedcba9876543210")
	now := time.Date(2026, 12, 24, 8, 0, 0, 0, time.UTC)
	code := LoginCode(key, now)
	for _, tc := range []struct {
		name string
		key  []byte
		code string
		at   time.Time
		want bool
	}{
		{"fresh", key, code, now.Add(time.Minute), true},
		{"expired", key, code, now.Add(CodeLifetime + time.Second), false},
		{"future", key, code, now.Add(-2 * time.Minute), false},
		{"other key", other, code, now, false},
		{"tampered", key, code[:len(code)-1] + "0", now, false},
		{"garbage", key, "nope", now, false},
		{"no key", nil, code, now, false},
	} {
		if got := ValidLoginCode(tc.key, tc.code, tc.at); got != tc.want {
			t.Errorf("%s: %v, want %v", tc.name, got, tc.want)
		}
	}
	if !ValidCookie(key, CookieValue(key)) || ValidCookie(other, CookieValue(key)) || ValidCookie(nil, "") {
		t.Fatal("cookie validation")
	}
}
