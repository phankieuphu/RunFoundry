// Package updater checks GitHub Releases for newer RunFoundry versions and
// upgrades the local binary either through Homebrew or by downloading,
// verifying (SHA-256), and atomically replacing the executable.
package updater

import (
	"archive/tar"
	"bufio"
	"compress/gzip"
	"context"
	"crypto/sha256"
	"encoding/hex"
	"encoding/json"
	"errors"
	"fmt"
	"io"
	"net/http"
	"net/url"
	"os"
	"os/exec"
	"path"
	"path/filepath"
	"regexp"
	"runtime"
	"strconv"
	"strings"
	"time"
)

const (
	// DefaultRepo is the canonical GitHub repository for releases.
	DefaultRepo = "phankieuphu/RunFoundry"
	// DefaultTapFormula is the Homebrew tap formula for RunFoundry.
	DefaultTapFormula = "phankieuphu/tap/runfoundry"
	// DefaultAPIBaseURL is the GitHub REST API base URL.
	DefaultAPIBaseURL = "https://api.github.com"

	maxMetadataBytes  = 1 << 20   // 1 MiB
	maxChecksumsBytes = 64 << 10  // 64 KiB
	maxArchiveBytes   = 100 << 20 // 100 MiB
	maxBinaryBytes    = 100 << 20 // 100 MiB
)

const (
	MethodHomebrew = "homebrew"
	MethodGitHub   = "github"
)

// Options configures a RunFoundry update check or installation.
type Options struct {
	CurrentVersion string
	TargetVersion  string
	CheckOnly      bool
	Force          bool
	Executable     string
	GOOS           string
	GOARCH         string
	Repo           string
	APIBaseURL     string
	HTTPClient     *http.Client
	// AllowInsecureHTTP is only for local httptest servers in unit tests.
	AllowInsecureHTTP bool
	// BrewRunner executes brew subcommands. Nil uses os/exec.
	BrewRunner func(ctx context.Context, out, errOut io.Writer, args ...string) error
	// BrewPrefix returns `brew --prefix runfoundry`. Nil uses os/exec.
	BrewPrefix func(ctx context.Context) (string, error)
	Out        io.Writer
	Err        io.Writer
}

// Result describes the outcome of Run.
type Result struct {
	CurrentVersion    string
	LatestVersion     string
	ReleaseURL        string
	Method            string
	Executable        string
	ExecutableChanged bool
	UpdateAvailable   bool
	Updated           bool
	IsDevBuild        bool
}

type githubRelease struct {
	TagName string        `json:"tag_name"`
	Name    string        `json:"name"`
	HTMLURL string        `json:"html_url"`
	Assets  []githubAsset `json:"assets"`
}

type githubAsset struct {
	Name               string `json:"name"`
	BrowserDownloadURL string `json:"browser_download_url"`
}

var (
	sha256Pattern = regexp.MustCompile(`^[a-f0-9]{64}$`)
	tagPattern    = regexp.MustCompile(`^v?[0-9A-Za-z][0-9A-Za-z._-]*$`)
)

// Run checks for a release and, unless CheckOnly is set or the binary is
// already up to date, installs it via Homebrew or atomic binary replacement.
func Run(ctx context.Context, opts Options) (Result, error) {
	opts = withDefaults(opts)
	exe, err := resolveExecutable(opts.Executable)
	if err != nil {
		return Result{}, fmt.Errorf("cannot locate the runfoundry binary: %w", err)
	}
	method := MethodGitHub
	if IsHomebrewInstall(exe) {
		method = MethodHomebrew
	}
	targetTag, err := normalizeTag(opts.TargetVersion)
	if err != nil {
		return Result{}, err
	}
	release, err := fetchRelease(ctx, opts, targetTag)
	if err != nil {
		return Result{}, err
	}
	if release.TagName == "" {
		return Result{}, errors.New("release metadata did not include a tag name")
	}

	res := Result{
		CurrentVersion: opts.CurrentVersion,
		LatestVersion:  release.TagName,
		ReleaseURL:     release.HTMLURL,
		Method:         method,
		Executable:     exe,
	}

	cmp, comparable := CompareVersions(opts.CurrentVersion, release.TagName)
	if !comparable {
		res.IsDevBuild = true
		res.UpdateAvailable = true
	} else if targetTag != "" {
		res.UpdateAvailable = cmp != 0
	} else {
		res.UpdateAvailable = cmp < 0
	}

	if opts.CheckOnly {
		printCheckSummary(opts.Out, res, targetTag != "")
		return res, nil
	}

	if res.IsDevBuild && !opts.Force {
		return res, fmt.Errorf("running a development build (%s); refusing to overwrite %s without --force (target release: %s)",
			opts.CurrentVersion, exe, release.TagName)
	}

	if !res.UpdateAvailable && !opts.Force {
		if comparable && targetTag == "" && cmp > 0 {
			fmt.Fprintf(opts.Out, "RunFoundry %s is newer than the latest release (%s).\n", formatTag(opts.CurrentVersion), release.TagName)
		} else {
			fmt.Fprintf(opts.Out, "RunFoundry is already up to date (%s).\n", formatTag(opts.CurrentVersion))
		}
		return res, nil
	}

	if method == MethodHomebrew {
		if targetTag != "" {
			return res, fmt.Errorf("RunFoundry is installed via Homebrew, which only upgrades to the latest version in %s.\n"+
				"To install %s manually, download it from %s", DefaultTapFormula, targetTag, releaseURL(opts.Repo, targetTag, release.HTMLURL))
		}
		newExe, brewVer, err := updateViaHomebrew(ctx, opts, exe)
		if err != nil {
			return res, err
		}
		res.Updated = true
		res.Executable = newExe
		res.ExecutableChanged = newExe != exe
		if brewVer != "" {
			if c, ok := CompareVersions(brewVer, release.TagName); ok && c < 0 {
				fmt.Fprintf(opts.Out, "Note: Homebrew installed %s, while GitHub latest is %s (the tap formula may still be syncing).\n",
					formatTag(brewVer), release.TagName)
			}
		}
		return res, nil
	}

	if err := updateFromGitHub(ctx, opts, release, exe); err != nil {
		return res, err
	}
	res.Updated = true
	return res, nil
}

// IsHomebrewInstall reports whether resolvedExe lives inside a Homebrew
// Cellar installation for RunFoundry.
func IsHomebrewInstall(resolvedExe string) bool {
	return strings.Contains(filepath.ToSlash(filepath.Clean(resolvedExe)), "/Cellar/runfoundry/")
}

// HomebrewCellarVersion extracts the version directory name from a resolved
// Homebrew Cellar path, or returns "" if the path is not in a Cellar.
func HomebrewCellarVersion(resolvedExe string) string {
	slashed := filepath.ToSlash(filepath.Clean(resolvedExe))
	const marker = "/Cellar/runfoundry/"
	_, rest, ok := strings.Cut(slashed, marker)
	if !ok {
		return ""
	}
	ver, _, ok := strings.Cut(rest, "/")
	if !ok {
		return ""
	}
	return ver
}

// CompareVersions compares two semver strings (with optional leading "v").
// It returns ok=false when either string is not a valid major.minor.patch
// version (such as "dev").
func CompareVersions(a, b string) (cmp int, ok bool) {
	va, okA := parseSemver(a)
	vb, okB := parseSemver(b)
	if !okA || !okB {
		return 0, false
	}
	switch {
	case va.major != vb.major:
		return cmpInt(va.major, vb.major), true
	case va.minor != vb.minor:
		return cmpInt(va.minor, vb.minor), true
	case va.patch != vb.patch:
		return cmpInt(va.patch, vb.patch), true
	}
	// Release version > prerelease version (1.2.3 > 1.2.3-rc.1).
	switch {
	case va.prerelease == "" && vb.prerelease == "":
		return 0, true
	case va.prerelease == "":
		return 1, true
	case vb.prerelease == "":
		return -1, true
	default:
		return comparePrerelease(va.prerelease, vb.prerelease), true
	}
}

type semver struct {
	major, minor, patch int
	prerelease          string
}

func parseSemver(raw string) (semver, bool) {
	s := strings.TrimSpace(raw)
	s = strings.TrimPrefix(s, "v")
	if s == "" || s == "dev" {
		return semver{}, false
	}
	// Strip optional build metadata (+...).
	if core, _, hasMeta := strings.Cut(s, "+"); hasMeta {
		s = core
	}
	core, pre, _ := strings.Cut(s, "-")
	parts := strings.Split(core, ".")
	if len(parts) != 3 {
		return semver{}, false
	}
	nums := make([]int, 3)
	for i, part := range parts {
		if part == "" {
			return semver{}, false
		}
		n, err := strconv.Atoi(part)
		if err != nil || n < 0 {
			return semver{}, false
		}
		nums[i] = n
	}
	return semver{major: nums[0], minor: nums[1], patch: nums[2], prerelease: pre}, true
}

func comparePrerelease(a, b string) int {
	pa := strings.Split(a, ".")
	pb := strings.Split(b, ".")
	for i := 0; i < len(pa) && i < len(pb); i++ {
		if pa[i] == pb[i] {
			continue
		}
		na, errA := strconv.Atoi(pa[i])
		nb, errB := strconv.Atoi(pb[i])
		switch {
		case errA == nil && errB == nil:
			return cmpInt(na, nb)
		case errA == nil:
			return -1
		case errB == nil:
			return 1
		default:
			return strings.Compare(pa[i], pb[i])
		}
	}
	return cmpInt(len(pa), len(pb))
}

func cmpInt(a, b int) int {
	if a < b {
		return -1
	}
	if a > b {
		return 1
	}
	return 0
}

func formatTag(v string) string {
	v = strings.TrimSpace(v)
	if v == "" || v == "dev" {
		return "dev"
	}
	if strings.HasPrefix(v, "v") {
		return v
	}
	return "v" + v
}

func withDefaults(opts Options) Options {
	if opts.CurrentVersion == "" {
		opts.CurrentVersion = "dev"
	}
	if opts.GOOS == "" {
		opts.GOOS = runtime.GOOS
	}
	if opts.GOARCH == "" {
		opts.GOARCH = runtime.GOARCH
	}
	if opts.Repo == "" {
		opts.Repo = DefaultRepo
	}
	if opts.APIBaseURL == "" {
		opts.APIBaseURL = DefaultAPIBaseURL
	}
	if opts.Out == nil {
		opts.Out = io.Discard
	}
	if opts.Err == nil {
		opts.Err = io.Discard
	}
	if opts.HTTPClient == nil {
		opts.HTTPClient = newHTTPClient(opts.AllowInsecureHTTP)
	}
	if opts.BrewRunner == nil {
		opts.BrewRunner = defaultBrewRunner
	}
	if opts.BrewPrefix == nil {
		opts.BrewPrefix = defaultBrewPrefix
	}
	return opts
}

func newHTTPClient(allowInsecure bool) *http.Client {
	return &http.Client{
		Timeout: 2 * time.Minute,
		CheckRedirect: func(req *http.Request, via []*http.Request) error {
			if len(via) >= 10 {
				return errors.New("stopped after 10 redirects")
			}
			if !allowInsecure && req.URL.Scheme != "https" {
				return fmt.Errorf("refusing non-HTTPS redirect to %s", req.URL.Scheme)
			}
			return nil
		},
	}
}

func resolveExecutable(exe string) (string, error) {
	if exe == "" {
		var err error
		exe, err = os.Executable()
		if err != nil {
			return "", err
		}
	}
	resolved, err := filepath.EvalSymlinks(exe)
	if err != nil {
		return "", err
	}
	return filepath.Abs(resolved)
}

func normalizeTag(raw string) (string, error) {
	tag := strings.TrimSpace(raw)
	if tag == "" {
		return "", nil
	}
	if !tagPattern.MatchString(tag) || strings.Contains(tag, "..") {
		return "", fmt.Errorf("invalid release version %q (expected something like v1.2.0)", raw)
	}
	if !strings.HasPrefix(tag, "v") {
		tag = "v" + tag
	}
	return tag, nil
}

func releaseURL(repo, tag, fallback string) string {
	if fallback != "" {
		return fallback
	}
	return fmt.Sprintf("https://github.com/%s/releases/tag/%s", repo, tag)
}

func printCheckSummary(out io.Writer, res Result, pinned bool) {
	fmt.Fprintf(out, "Current version  %s\n", formatTag(res.CurrentVersion))
	if pinned {
		fmt.Fprintf(out, "Target version   %s\n", res.LatestVersion)
	} else {
		fmt.Fprintf(out, "Latest release   %s\n", res.LatestVersion)
	}
	fmt.Fprintf(out, "Install method   %s (%s)\n", res.Method, res.Executable)
	switch {
	case res.IsDevBuild:
		fmt.Fprintf(out, "\nRunning a development build; run `runfoundry update --force` to install %s.\n", res.LatestVersion)
	case res.UpdateAvailable:
		fmt.Fprintf(out, "\nUpdate available! Run `runfoundry update` to install %s.\n", res.LatestVersion)
	default:
		fmt.Fprintf(out, "\nRunFoundry is up to date.\n")
	}
	if res.ReleaseURL != "" && (res.UpdateAvailable || res.IsDevBuild) {
		fmt.Fprintf(out, "Release notes    %s\n", res.ReleaseURL)
	}
}

func fetchRelease(ctx context.Context, opts Options, targetTag string) (githubRelease, error) {
	base := strings.TrimRight(opts.APIBaseURL, "/")
	endpoint := fmt.Sprintf("%s/repos/%s/releases/latest", base, opts.Repo)
	if targetTag != "" {
		endpoint = fmt.Sprintf("%s/repos/%s/releases/tags/%s", base, opts.Repo, url.PathEscape(targetTag))
	}
	if err := validateURL(endpoint, opts.AllowInsecureHTTP); err != nil {
		return githubRelease{}, err
	}
	reqCtx, cancel := context.WithTimeout(ctx, 20*time.Second)
	defer cancel()
	req, err := http.NewRequestWithContext(reqCtx, http.MethodGet, endpoint, nil)
	if err != nil {
		return githubRelease{}, err
	}
	req.Header.Set("Accept", "application/vnd.github+json")
	req.Header.Set("User-Agent", "runfoundry/"+opts.CurrentVersion)
	resp, err := opts.HTTPClient.Do(req)
	if err != nil {
		return githubRelease{}, fmt.Errorf("check GitHub Releases: %w", err)
	}
	defer resp.Body.Close()

	switch resp.StatusCode {
	case http.StatusOK:
	case http.StatusNotFound:
		if targetTag != "" {
			return githubRelease{}, fmt.Errorf("release %s was not found in %s", targetTag, opts.Repo)
		}
		return githubRelease{}, fmt.Errorf("no published releases found in %s", opts.Repo)
	case http.StatusForbidden, http.StatusTooManyRequests:
		return githubRelease{}, fmt.Errorf("GitHub API rate limit reached (HTTP %d); try again shortly", resp.StatusCode)
	default:
		return githubRelease{}, fmt.Errorf("GitHub Releases returned HTTP %d", resp.StatusCode)
	}
	var release githubRelease
	if err := json.NewDecoder(io.LimitReader(resp.Body, maxMetadataBytes)).Decode(&release); err != nil {
		return githubRelease{}, fmt.Errorf("parse release metadata: %w", err)
	}
	return release, nil
}

func validateURL(raw string, allowInsecure bool) error {
	parsed, err := url.Parse(raw)
	if err != nil {
		return fmt.Errorf("invalid URL %q: %w", raw, err)
	}
	if parsed.Scheme == "https" {
		return nil
	}
	if allowInsecure && parsed.Scheme == "http" {
		return nil
	}
	return fmt.Errorf("refusing non-HTTPS URL scheme %q", parsed.Scheme)
}

func defaultBrewRunner(ctx context.Context, out, errOut io.Writer, args ...string) error {
	brewPath, err := exec.LookPath("brew")
	if err != nil {
		return errors.New("RunFoundry appears to be installed via Homebrew, but `brew` was not found in PATH")
	}
	cmd := exec.CommandContext(ctx, brewPath, args...)
	cmd.Stdout = out
	cmd.Stderr = errOut
	return cmd.Run()
}

func defaultBrewPrefix(ctx context.Context) (string, error) {
	brewPath, err := exec.LookPath("brew")
	if err != nil {
		return "", err
	}
	out, err := exec.CommandContext(ctx, brewPath, "--prefix", "runfoundry").Output()
	if err != nil {
		return "", err
	}
	return strings.TrimSpace(string(out)), nil
}

func updateViaHomebrew(ctx context.Context, opts Options, oldExe string) (string, string, error) {
	fmt.Fprintf(opts.Out, "Updating RunFoundry via Homebrew (%s)...\n", DefaultTapFormula)
	if err := opts.BrewRunner(ctx, opts.Out, opts.Err, "update"); err != nil {
		return "", "", fmt.Errorf("brew update failed: %w", err)
	}
	if err := opts.BrewRunner(ctx, opts.Out, opts.Err, "upgrade", DefaultTapFormula); err != nil {
		return "", "", fmt.Errorf("brew upgrade %s failed: %w", DefaultTapFormula, err)
	}
	newExe := oldExe
	if prefix, err := opts.BrewPrefix(ctx); err == nil && prefix != "" {
		candidate := filepath.Join(prefix, "bin", "runfoundry")
		if resolved, err := filepath.EvalSymlinks(candidate); err == nil {
			if abs, err := filepath.Abs(resolved); err == nil {
				newExe = abs
			}
		}
	}
	return newExe, HomebrewCellarVersion(newExe), nil
}

func updateFromGitHub(ctx context.Context, opts Options, release githubRelease, exe string) error {
	if (opts.GOOS != "darwin" && opts.GOOS != "linux") || (opts.GOARCH != "amd64" && opts.GOARCH != "arm64") {
		return fmt.Errorf("prebuilt binaries are only published for darwin/linux on amd64/arm64 (got %s/%s)", opts.GOOS, opts.GOARCH)
	}
	ver := strings.TrimPrefix(release.TagName, "v")
	archiveName := fmt.Sprintf("runfoundry_%s_%s_%s.tar.gz", ver, opts.GOOS, opts.GOARCH)

	archiveAsset, ok := findAsset(release.Assets, archiveName)
	if !ok {
		return fmt.Errorf("release %s does not include %s", release.TagName, archiveName)
	}
	checksumAsset, ok := findAsset(release.Assets, "checksums.txt")
	if !ok {
		return fmt.Errorf("release %s does not include checksums.txt; refusing unverified download", release.TagName)
	}
	if err := validateURL(archiveAsset.BrowserDownloadURL, opts.AllowInsecureHTTP); err != nil {
		return err
	}
	if err := validateURL(checksumAsset.BrowserDownloadURL, opts.AllowInsecureHTTP); err != nil {
		return err
	}

	dir := filepath.Dir(exe)
	if err := probeWritable(dir); err != nil {
		return fmt.Errorf("cannot replace %s: %w (re-run with write permissions to %s, or download %s manually)",
			exe, err, dir, archiveName)
	}

	fmt.Fprintf(opts.Out, "Downloading %s (%s)...\n", archiveName, release.TagName)
	checksumsData, err := downloadBytes(ctx, opts, checksumAsset.BrowserDownloadURL, maxChecksumsBytes)
	if err != nil {
		return fmt.Errorf("download checksums.txt: %w", err)
	}
	expectedSHA, err := lookupChecksum(checksumsData, archiveName)
	if err != nil {
		return err
	}

	archiveFile, actualSHA, err := downloadTempFile(ctx, opts, archiveAsset.BrowserDownloadURL, maxArchiveBytes)
	if err != nil {
		return fmt.Errorf("download %s: %w", archiveName, err)
	}
	defer os.Remove(archiveFile)

	if actualSHA != expectedSHA {
		return fmt.Errorf("checksum mismatch for %s: expected %s, got %s", archiveName, expectedSHA, actualSHA)
	}

	tmpBin, err := extractBinary(archiveFile, dir)
	if err != nil {
		return fmt.Errorf("extract %s: %w", archiveName, err)
	}
	cleanup := true
	defer func() {
		if cleanup {
			os.Remove(tmpBin)
		}
	}()

	if err := os.Chmod(tmpBin, 0o755); err != nil {
		return fmt.Errorf("chmod updated binary: %w", err)
	}
	if err := os.Rename(tmpBin, exe); err != nil {
		return fmt.Errorf("replace %s: %w", exe, err)
	}
	cleanup = false
	fmt.Fprintf(opts.Out, "Updated %s to %s (SHA-256 verified).\n", exe, release.TagName)
	return nil
}

func findAsset(assets []githubAsset, name string) (githubAsset, bool) {
	for _, asset := range assets {
		if asset.Name == name {
			return asset, true
		}
	}
	return githubAsset{}, false
}

func probeWritable(dir string) error {
	f, err := os.CreateTemp(dir, ".runfoundry-update-probe-*")
	if err != nil {
		return err
	}
	name := f.Name()
	f.Close()
	return os.Remove(name)
}

func downloadBytes(ctx context.Context, opts Options, rawURL string, limit int64) ([]byte, error) {
	req, err := http.NewRequestWithContext(ctx, http.MethodGet, rawURL, nil)
	if err != nil {
		return nil, err
	}
	req.Header.Set("User-Agent", "runfoundry/"+opts.CurrentVersion)
	resp, err := opts.HTTPClient.Do(req)
	if err != nil {
		return nil, err
	}
	defer resp.Body.Close()
	if resp.StatusCode != http.StatusOK {
		return nil, fmt.Errorf("HTTP %d", resp.StatusCode)
	}
	data, err := io.ReadAll(io.LimitReader(resp.Body, limit+1))
	if err != nil {
		return nil, err
	}
	if int64(len(data)) > limit {
		return nil, fmt.Errorf("response exceeded %d bytes", limit)
	}
	return data, nil
}

func lookupChecksum(data []byte, filename string) (string, error) {
	scanner := bufio.NewScanner(strings.NewReader(string(data)))
	for scanner.Scan() {
		fields := strings.Fields(scanner.Text())
		if len(fields) != 2 {
			continue
		}
		sum := strings.ToLower(fields[0])
		name := strings.TrimPrefix(fields[1], "*")
		if name == filename {
			if !sha256Pattern.MatchString(sum) {
				return "", fmt.Errorf("invalid SHA-256 checksum for %s", filename)
			}
			return sum, nil
		}
	}
	if err := scanner.Err(); err != nil {
		return "", err
	}
	return "", fmt.Errorf("checksums.txt does not contain an entry for %s", filename)
}

func downloadTempFile(ctx context.Context, opts Options, rawURL string, limit int64) (string, string, error) {
	req, err := http.NewRequestWithContext(ctx, http.MethodGet, rawURL, nil)
	if err != nil {
		return "", "", err
	}
	req.Header.Set("User-Agent", "runfoundry/"+opts.CurrentVersion)
	resp, err := opts.HTTPClient.Do(req)
	if err != nil {
		return "", "", err
	}
	defer resp.Body.Close()
	if resp.StatusCode != http.StatusOK {
		return "", "", fmt.Errorf("HTTP %d", resp.StatusCode)
	}
	tmp, err := os.CreateTemp("", "runfoundry-archive-*.tar.gz")
	if err != nil {
		return "", "", err
	}
	tmpPath := tmp.Name()
	cleanup := true
	defer func() {
		if cleanup {
			tmp.Close()
			os.Remove(tmpPath)
		}
	}()

	hasher := sha256.New()
	written, err := io.Copy(io.MultiWriter(tmp, hasher), io.LimitReader(resp.Body, limit+1))
	if err != nil {
		return "", "", err
	}
	if written > limit {
		return "", "", fmt.Errorf("archive exceeded %d bytes", limit)
	}
	if err := tmp.Close(); err != nil {
		return "", "", err
	}
	cleanup = false
	return tmpPath, hex.EncodeToString(hasher.Sum(nil)), nil
}

func extractBinary(archivePath, destDir string) (string, error) {
	f, err := os.Open(archivePath)
	if err != nil {
		return "", err
	}
	defer f.Close()

	gz, err := gzip.NewReader(f)
	if err != nil {
		return "", err
	}
	defer gz.Close()

	tr := tar.NewReader(gz)
	var tmpPath string
	found := false
	cleanup := func() {
		if tmpPath != "" {
			os.Remove(tmpPath)
			tmpPath = ""
		}
	}

	for {
		hdr, err := tr.Next()
		if errors.Is(err, io.EOF) {
			break
		}
		if err != nil {
			cleanup()
			return "", err
		}
		clean := path.Clean(hdr.Name)
		if strings.HasPrefix(clean, "/") || clean == ".." || strings.HasPrefix(clean, "../") {
			cleanup()
			return "", fmt.Errorf("unsafe path in archive: %q", hdr.Name)
		}
		if clean != "runfoundry" {
			continue
		}
		if hdr.Typeflag != tar.TypeReg {
			cleanup()
			return "", fmt.Errorf("archive entry %q is not a regular file", hdr.Name)
		}
		if found {
			cleanup()
			return "", errors.New("archive contains multiple runfoundry entries")
		}
		found = true

		tmp, err := os.CreateTemp(destDir, ".runfoundry-update-*")
		if err != nil {
			return "", err
		}
		tmpPath = tmp.Name()
		written, err := io.Copy(tmp, io.LimitReader(tr, maxBinaryBytes+1))
		if err != nil {
			tmp.Close()
			cleanup()
			return "", err
		}
		if written > maxBinaryBytes {
			tmp.Close()
			cleanup()
			return "", fmt.Errorf("binary exceeded %d bytes", maxBinaryBytes)
		}
		if err := tmp.Sync(); err != nil {
			tmp.Close()
			cleanup()
			return "", err
		}
		if err := tmp.Close(); err != nil {
			cleanup()
			return "", err
		}
	}

	if !found {
		return "", errors.New("archive does not contain a runfoundry binary")
	}
	return tmpPath, nil
}
