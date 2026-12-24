// Package localsession authenticates the browser of the OS user who runs
// RunFoundry when no bearer token is configured.
//
// A random key in an owner-only file (KeyPath) is the secret. Only that OS
// user can read it, so only they can make a sign-in link: LoginCode signs a
// timestamp with the key, and the server exchanges a fresh code for a
// session cookie (HttpOnly, SameSite=Strict) whose value is derived from
// the key. Other local users, other machines and web pages cannot obtain
// the cookie, so they get no principal and cannot change preferences or
// supervise runs.
package localsession

import (
	"crypto/hmac"
	"crypto/rand"
	"crypto/sha256"
	"crypto/subtle"
	"encoding/hex"
	"errors"
	"fmt"
	"io/fs"
	"os"
	"path/filepath"
	"strconv"
	"strings"
	"time"
)

// CookieName is the session cookie.
const CookieName = "runfoundry_session"

// LoginPath is the server path that exchanges a login code for the cookie.
const LoginPath = "/auth/local"

// CodeLifetime bounds how long a sign-in link works.
const CodeLifetime = 10 * time.Minute

// EnvKeyFile overrides KeyPath, for tests and separate profiles.
const EnvKeyFile = "RUNFOUNDRY_SESSION_KEY_FILE"

const keyBytes = 32

// KeyPath is $RUNFOUNDRY_SESSION_KEY_FILE, else
// <user config dir>/runfoundry/local-session.key.
func KeyPath() (string, error) {
	if path := os.Getenv(EnvKeyFile); path != "" {
		return filepath.Abs(path)
	}
	dir, err := os.UserConfigDir()
	if err != nil {
		return "", err
	}
	return filepath.Join(dir, "runfoundry", "local-session.key"), nil
}

// LoadOrCreateKey returns the key in path, creating it (mode 0600, in a
// 0700 directory) when missing. It refuses a key others can read.
func LoadOrCreateKey(path string) ([]byte, error) {
	key, err := LoadKey(path)
	if err == nil || !errors.Is(err, fs.ErrNotExist) {
		return key, err
	}
	if err := os.MkdirAll(filepath.Dir(path), 0o700); err != nil {
		return nil, err
	}
	key = make([]byte, keyBytes)
	if _, err := rand.Read(key); err != nil {
		return nil, err
	}
	file, err := os.OpenFile(path, os.O_WRONLY|os.O_CREATE|os.O_EXCL, 0o600)
	if errors.Is(err, fs.ErrExist) {
		// Another process created it first.
		return LoadKey(path)
	}
	if err != nil {
		return nil, err
	}
	if _, err := file.WriteString(hex.EncodeToString(key) + "\n"); err != nil {
		file.Close()
		return nil, err
	}
	return key, file.Close()
}

// LoadKey reads an existing key.
func LoadKey(path string) ([]byte, error) {
	info, err := os.Stat(path)
	if err != nil {
		return nil, err
	}
	if info.Mode().Perm()&0o077 != 0 {
		return nil, fmt.Errorf("%s is readable by other users (mode %o); run chmod 600 on it", path, info.Mode().Perm())
	}
	data, err := os.ReadFile(path)
	if err != nil {
		return nil, err
	}
	key, err := hex.DecodeString(strings.TrimSpace(string(data)))
	if err != nil || len(key) != keyBytes {
		return nil, fmt.Errorf("%s does not hold a valid session key; delete it to make a new one", path)
	}
	return key, nil
}

func mac(key []byte, message string) string {
	h := hmac.New(sha256.New, key)
	h.Write([]byte(message))
	return hex.EncodeToString(h.Sum(nil))
}

// CookieValue is the session cookie's value for key.
func CookieValue(key []byte) string { return mac(key, "runfoundry-local-session-v1") }

// ValidCookie reports whether value is the session cookie for key.
func ValidCookie(key []byte, value string) bool {
	return len(key) > 0 && subtle.ConstantTimeCompare([]byte(value), []byte(CookieValue(key))) == 1
}

// LoginCode is a sign-in code made at now, valid for CodeLifetime.
func LoginCode(key []byte, now time.Time) string {
	ts := strconv.FormatInt(now.Unix(), 10)
	return ts + "." + mac(key, "runfoundry-login-v1:"+ts)
}

// ValidLoginCode reports whether code was made with key within
// CodeLifetime of now.
func ValidLoginCode(key []byte, code string, now time.Time) bool {
	ts, sig, ok := strings.Cut(code, ".")
	if !ok || len(key) == 0 {
		return false
	}
	unix, err := strconv.ParseInt(ts, 10, 64)
	if err != nil {
		return false
	}
	age := now.Sub(time.Unix(unix, 0))
	if age < -time.Minute || age > CodeLifetime {
		return false
	}
	return subtle.ConstantTimeCompare([]byte(sig), []byte(mac(key, "runfoundry-login-v1:"+ts))) == 1
}

// LoginURL is the sign-in link for the server at baseURL.
func LoginURL(baseURL string, key []byte, now time.Time) string {
	return strings.TrimRight(baseURL, "/") + LoginPath + "?code=" + LoginCode(key, now)
}
