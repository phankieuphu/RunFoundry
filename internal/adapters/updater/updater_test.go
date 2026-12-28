package updater

import (
	"archive/tar"
	"bytes"
	"compress/gzip"
	"context"
	"crypto/sha256"
	"encoding/hex"
	"encoding/json"
	"errors"
	"io"
	"net/http"
	"net/http/httptest"
	"os"
	"path/filepath"
	"strings"
	"testing"
)

func buildTarGz(t *testing.T, entries map[string]struct {
	body []byte
	kind byte
}) []byte {
	t.Helper()
	var buf bytes.Buffer
	gw := gzip.NewWriter(&buf)
	tw := tar.NewWriter(gw)
	for name, e := range entries {
		kind := e.kind
		if kind == 0 {
			kind = tar.TypeReg
		}
		hdr := &tar.Header{Name: name, Mode: 0o755, Size: int64(len(e.body)), Typeflag: kind}
		if err := tw.WriteHeader(hdr); err != nil {
			t.Fatal(err)
		}
		if len(e.body) > 0 {
			if _, err := tw.Write(e.body); err != nil {
				t.Fatal(err)
			}
		}
	}
	if err := tw.Close(); err != nil {
		t.Fatal(err)
	}
	if err := gw.Close(); err != nil {
		t.Fatal(err)
	}
	return buf.Bytes()
}

func sha256Hex(b []byte) string {
	s := sha256.Sum256(b)
	return hex.EncodeToString(s[:])
}

func TestCompareVersions(t *testing.T) {
	tests := []struct {
		a, b string
		cmp  int
		ok   bool
	}{
		{"1.0.0", "1.1.0", -1, true},
		{"v1.1.0", "v1.1.0", 0, true},
		{"v1.2.0", "1.1.9", 1, true},
		{"v1.2.0-rc.1", "v1.2.0", -1, true},
		{"v1.2.0-rc.2", "v1.2.0-rc.10", -1, true},
		{"dev", "v1.1.0", 0, false},
		{"v1.1.0", "dev", 0, false},
		{"not-a-version", "v1.1.0", 0, false},
	}
	for _, tc := range tests {
		cmp, ok := CompareVersions(tc.a, tc.b)
		if cmp != tc.cmp || ok != tc.ok {
			t.Errorf("CompareVersions(%q, %q) = (%d, %v), want (%d, %v)", tc.a, tc.b, cmp, ok, tc.cmp, tc.ok)
		}
	}
}

func TestIsHomebrewInstallAndVersion(t *testing.T) {
	paths := []struct {
		path string
		brew bool
		ver  string
	}{
		{"/opt/homebrew/Cellar/runfoundry/1.1.0/bin/runfoundry", true, "1.1.0"},
		{"/home/linuxbrew/.linuxbrew/Cellar/runfoundry/1.2.0/bin/runfoundry", true, "1.2.0"},
		{"/usr/local/bin/runfoundry", false, ""},
	}
	for _, tc := range paths {
		if got := IsHomebrewInstall(tc.path); got != tc.brew {
			t.Errorf("IsHomebrewInstall(%q) = %v, want %v", tc.path, got, tc.brew)
		}
		if got := HomebrewCellarVersion(tc.path); got != tc.ver {
			t.Errorf("HomebrewCellarVersion(%q) = %q, want %q", tc.path, got, tc.ver)
		}
	}
}

func newFakeReleaseServer(t *testing.T, tag, archiveName string, archive []byte, checksumOverride string) *httptest.Server {
	t.Helper()
	var srv *httptest.Server
	srv = httptest.NewServer(http.HandlerFunc(func(w http.ResponseWriter, r *http.Request) {
		switch r.URL.Path {
		case "/repos/phankieuphu/RunFoundry/releases/latest",
			"/repos/phankieuphu/RunFoundry/releases/tags/" + tag:
			rel := githubRelease{
				TagName: tag,
				HTMLURL: srv.URL + "/releases/tag/" + tag,
				Assets: []githubAsset{
					{Name: archiveName, BrowserDownloadURL: srv.URL + "/dl/" + archiveName},
					{Name: "checksums.txt", BrowserDownloadURL: srv.URL + "/dl/checksums.txt"},
				},
			}
			json.NewEncoder(w).Encode(rel)
		case "/dl/" + archiveName:
			w.Write(archive)
		case "/dl/checksums.txt":
			sum := checksumOverride
			if sum == "" {
				sum = sha256Hex(archive)
			}
			w.Write([]byte(sum + "  " + archiveName + "\n"))
		default:
			http.NotFound(w, r)
		}
	}))
	t.Cleanup(srv.Close)
	return srv
}

func TestUpdateFromGitHubSuccess(t *testing.T) {
	dir := t.TempDir()
	exe := filepath.Join(dir, "runfoundry")
	if err := os.WriteFile(exe, []byte("old-binary"), 0o755); err != nil {
		t.Fatal(err)
	}
	archiveName := "runfoundry_1.2.0_linux_amd64.tar.gz"
	archive := buildTarGz(t, map[string]struct {
		body []byte
		kind byte
	}{
		"runfoundry": {body: []byte("new-binary-1.2.0")},
		"README.md":  {body: []byte("ignored")},
	})
	srv := newFakeReleaseServer(t, "v1.2.0", archiveName, archive, "")

	var out bytes.Buffer
	res, err := Run(context.Background(), Options{
		CurrentVersion:    "1.1.0",
		Executable:        exe,
		GOOS:              "linux",
		GOARCH:            "amd64",
		APIBaseURL:        srv.URL,
		AllowInsecureHTTP: true,
		Out:               &out,
	})
	if err != nil {
		t.Fatalf("Run: %v", err)
	}
	if !res.Updated || !res.UpdateAvailable || res.LatestVersion != "v1.2.0" || res.Method != MethodGitHub {
		t.Fatalf("unexpected result: %+v", res)
	}
	got, err := os.ReadFile(exe)
	if err != nil {
		t.Fatal(err)
	}
	if string(got) != "new-binary-1.2.0" {
		t.Fatalf("binary content = %q, want new-binary-1.2.0", got)
	}
}

func TestUpdateFromGitHubChecksumMismatchLeavesBinaryUntouched(t *testing.T) {
	dir := t.TempDir()
	exe := filepath.Join(dir, "runfoundry")
	if err := os.WriteFile(exe, []byte("old-binary"), 0o755); err != nil {
		t.Fatal(err)
	}
	archiveName := "runfoundry_1.2.0_linux_amd64.tar.gz"
	archive := buildTarGz(t, map[string]struct {
		body []byte
		kind byte
	}{
		"runfoundry": {body: []byte("tampered")},
	})
	srv := newFakeReleaseServer(t, "v1.2.0", archiveName, archive, strings.Repeat("0", 64))

	_, err := Run(context.Background(), Options{
		CurrentVersion:    "1.1.0",
		Executable:        exe,
		GOOS:              "linux",
		GOARCH:            "amd64",
		APIBaseURL:        srv.URL,
		AllowInsecureHTTP: true,
	})
	if err == nil || !strings.Contains(err.Error(), "checksum mismatch") {
		t.Fatalf("expected checksum mismatch error, got %v", err)
	}
	got, _ := os.ReadFile(exe)
	if string(got) != "old-binary" {
		t.Fatalf("binary was modified on checksum failure: %q", got)
	}
}

func TestUpdateUpToDateAndCheckOnlyAndDevGuard(t *testing.T) {
	dir := t.TempDir()
	exe := filepath.Join(dir, "runfoundry")
	if err := os.WriteFile(exe, []byte("old"), 0o755); err != nil {
		t.Fatal(err)
	}
	srv := newFakeReleaseServer(t, "v1.1.0", "runfoundry_1.1.0_linux_amd64.tar.gz", nil, "")

	var out bytes.Buffer
	res, err := Run(context.Background(), Options{
		CurrentVersion:    "v1.1.0",
		Executable:        exe,
		GOOS:              "linux",
		GOARCH:            "amd64",
		APIBaseURL:        srv.URL,
		AllowInsecureHTTP: true,
		Out:               &out,
	})
	if err != nil || res.Updated || res.UpdateAvailable {
		t.Fatalf("up-to-date: res=%+v err=%v", res, err)
	}

	out.Reset()
	res, err = Run(context.Background(), Options{
		CurrentVersion:    "v1.0.0",
		CheckOnly:         true,
		Executable:        exe,
		GOOS:              "linux",
		GOARCH:            "amd64",
		APIBaseURL:        srv.URL,
		AllowInsecureHTTP: true,
		Out:               &out,
	})
	if err != nil || res.Updated || !res.UpdateAvailable || !strings.Contains(out.String(), "Update available") {
		t.Fatalf("check-only: res=%+v err=%v out=%s", res, err, out.String())
	}

	_, err = Run(context.Background(), Options{
		CurrentVersion:    "dev",
		Executable:        exe,
		GOOS:              "linux",
		GOARCH:            "amd64",
		APIBaseURL:        srv.URL,
		AllowInsecureHTTP: true,
	})
	if err == nil || !strings.Contains(err.Error(), "--force") {
		t.Fatalf("expected dev guard error, got %v", err)
	}
}

func TestUpdateViaHomebrew(t *testing.T) {
	// Resolve the temp dir: on macOS it lives under /var, a symlink to
	// /private/var, and the updater reports fully resolved executable paths.
	root, err := filepath.EvalSymlinks(t.TempDir())
	if err != nil {
		t.Fatal(err)
	}
	oldExe := filepath.Join(root, "Cellar", "runfoundry", "1.1.0", "bin", "runfoundry")
	newExe := filepath.Join(root, "Cellar", "runfoundry", "1.2.0", "bin", "runfoundry")
	prefix := filepath.Join(root, "opt", "runfoundry")
	for _, p := range []string{oldExe, newExe} {
		if err := os.MkdirAll(filepath.Dir(p), 0o755); err != nil {
			t.Fatal(err)
		}
		if err := os.WriteFile(p, []byte("bin"), 0o755); err != nil {
			t.Fatal(err)
		}
	}
	if err := os.MkdirAll(filepath.Dir(prefix), 0o755); err != nil {
		t.Fatal(err)
	}
	if err := os.Symlink(filepath.Join(root, "Cellar", "runfoundry", "1.2.0"), prefix); err != nil {
		t.Fatal(err)
	}
	srv := newFakeReleaseServer(t, "v1.2.0", "runfoundry_1.2.0_darwin_arm64.tar.gz", nil, "")

	var calls [][]string
	res, err := Run(context.Background(), Options{
		CurrentVersion:    "1.1.0",
		Executable:        oldExe,
		APIBaseURL:        srv.URL,
		AllowInsecureHTTP: true,
		BrewRunner: func(_ context.Context, _, _ io.Writer, args ...string) error {
			calls = append(calls, args)
			return nil
		},
		BrewPrefix: func(context.Context) (string, error) {
			return prefix, nil
		},
	})
	if err != nil {
		t.Fatalf("homebrew update: %v", err)
	}
	if !res.Updated || res.Method != MethodHomebrew || !res.ExecutableChanged || res.Executable != newExe {
		t.Fatalf("unexpected result: %+v", res)
	}
	if len(calls) != 2 || strings.Join(calls[0], " ") != "update" || strings.Join(calls[1], " ") != "upgrade "+DefaultTapFormula {
		t.Fatalf("unexpected brew calls: %v", calls)
	}

	// Refuses pinned --version with Homebrew.
	_, err = Run(context.Background(), Options{
		CurrentVersion:    "1.1.0",
		TargetVersion:     "v1.2.0",
		Executable:        oldExe,
		APIBaseURL:        srv.URL,
		AllowInsecureHTTP: true,
		BrewRunner: func(context.Context, io.Writer, io.Writer, ...string) error {
			return errors.New("brew must not run for pinned version")
		},
	})
	if err == nil || !strings.Contains(err.Error(), "Homebrew") {
		t.Fatalf("expected Homebrew pinned-version error, got %v", err)
	}
}

func TestExtractBinaryRejectsPathTraversal(t *testing.T) {
	dir := t.TempDir()
	archive := filepath.Join(dir, "bad.tar.gz")
	data := buildTarGz(t, map[string]struct {
		body []byte
		kind byte
	}{
		"../evil": {body: []byte("boom")},
	})
	if err := os.WriteFile(archive, data, 0o600); err != nil {
		t.Fatal(err)
	}
	if _, err := extractBinary(archive, dir); err == nil || !strings.Contains(err.Error(), "unsafe path") {
		t.Fatalf("expected unsafe path error, got %v", err)
	}
}
