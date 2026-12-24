package service

import (
	"bufio"
	"context"
	"errors"
	"fmt"
	"io"
	"io/fs"
	"os"
	"path/filepath"
	"regexp"
	"strings"
	"sync"
	"time"
)

// Log rotation defaults: about 60 MB at most.
const (
	MaxLogBytes  = 10 << 20
	KeptLogFiles = 5
)

const redacted = "[REDACTED]"

// redactions hide credentials in log text. Each pattern keeps its first
// group and replaces the rest of the match.
var redactions = []struct {
	pattern     *regexp.Regexp
	replacement string
}{
	// Authorization headers, in any quoting: Authorization: Bearer abc.
	{regexp.MustCompile(`(?i)(authorization["']?\s*[:=]\s*["']?)(?:(?:bearer|basic|token)\s+)?[^\s"',;]+`), "${1}" + redacted},
	{regexp.MustCompile(`(?i)\b(bearer\s+)[A-Za-z0-9._~+/=-]+`), "${1}" + redacted},
	// Passwords in URLs: postgres://user:secret@host.
	{regexp.MustCompile(`(?i)\b([a-z][a-z0-9+.-]*://[^:/\s@"']*:)[^@\s/"']+@`), "${1}" + redacted + "@"},
	// Command-line secrets: -auth-token value, --auth-token=value.
	// A value after a space must look like a secret (8+ characters), so
	// prose such as "set -auth-token or …" stays readable.
	{regexp.MustCompile(`(?i)(-{1,2}(?:auth-token|token|password|api-key)=)[^\s"']+`), "${1}" + redacted},
	{regexp.MustCompile(`(?i)(-{1,2}(?:auth-token|token|password|api-key)\s+)[^\s"'-][^\s"']{7,}`), "${1}" + redacted},
	// KEY=value, "key":"value" and key: value for secret-looking names.
	{regexp.MustCompile(`(?i)\b([A-Za-z0-9_.-]*(?:token|secret|password|passwd|api[_-]?key|access[_-]?key|private[_-]?key|credential)[A-Za-z0-9_.-]*["']?\s*[=:]\s*["']?)[^\s"',&;]+`), "${1}" + redacted},
	// Well-known API key formats.
	{regexp.MustCompile(`\b(?:sk-(?:ant-)?[A-Za-z0-9_-]{16,}|gh[pousr]_[A-Za-z0-9]{20,}|github_pat_[A-Za-z0-9_]{20,}|xox[abpr]-[A-Za-z0-9-]{10,}|AKIA[0-9A-Z]{16})\b`), redacted},
}

// Redact hides credentials in text: authorization headers, bearer tokens,
// URL passwords, secret-looking settings and well-known API key formats.
func Redact(text string) string {
	for _, r := range redactions {
		text = r.pattern.ReplaceAllString(text, r.replacement)
	}
	return text
}

// RotatingWriter appends redacted text to a log file readable only by its
// owner, rotating it to path.1 … path.N when it would exceed its size.
type RotatingWriter struct {
	mu   sync.Mutex
	path string
	max  int64
	keep int
	file *os.File
	size int64
}

// OpenLog opens path for appending, creating its directory (0700) and the
// file (0600).
func OpenLog(path string, maxBytes int64, keep int) (*RotatingWriter, error) {
	if err := ensurePrivateDir(filepath.Dir(path)); err != nil {
		return nil, err
	}
	w := &RotatingWriter{path: path, max: maxBytes, keep: keep}
	if err := w.open(); err != nil {
		return nil, err
	}
	return w, nil
}

func (w *RotatingWriter) open() error {
	file, err := os.OpenFile(w.path, os.O_WRONLY|os.O_APPEND|os.O_CREATE, 0o600)
	if err != nil {
		return err
	}
	if err := file.Chmod(0o600); err != nil {
		file.Close()
		return err
	}
	info, err := file.Stat()
	if err != nil {
		file.Close()
		return err
	}
	w.file, w.size = file, info.Size()
	return nil
}

// Write redacts p and appends it. It reports len(p) on success.
func (w *RotatingWriter) Write(p []byte) (int, error) {
	text := Redact(string(p))
	w.mu.Lock()
	defer w.mu.Unlock()
	if w.file == nil {
		return 0, errors.New("log is closed")
	}
	if w.size > 0 && w.size+int64(len(text)) > w.max {
		if err := w.rotate(); err != nil {
			return 0, err
		}
	}
	n, err := io.WriteString(w.file, text)
	w.size += int64(n)
	if err != nil {
		return 0, err
	}
	return len(p), nil
}

func (w *RotatingWriter) rotate() error {
	if err := w.file.Close(); err != nil {
		return err
	}
	w.file = nil
	for i := w.keep - 1; i >= 1; i-- {
		os.Rename(fmt.Sprintf("%s.%d", w.path, i), fmt.Sprintf("%s.%d", w.path, i+1))
	}
	if w.keep >= 1 {
		if err := os.Rename(w.path, w.path+".1"); err != nil && !errors.Is(err, fs.ErrNotExist) {
			return err
		}
	} else {
		os.Remove(w.path)
	}
	return w.open()
}

// Close closes the current file.
func (w *RotatingWriter) Close() error {
	w.mu.Lock()
	defer w.mu.Unlock()
	if w.file == nil {
		return nil
	}
	err := w.file.Close()
	w.file = nil
	return err
}

// tailLines returns the last n lines of the log, reading the newest
// rotated file too when the current one is short.
func tailLines(path string, n int) ([]string, error) {
	if n <= 0 {
		return nil, nil
	}
	var lines []string
	found := false
	for _, name := range []string{path + ".1", path} {
		file, err := os.Open(name)
		if errors.Is(err, fs.ErrNotExist) {
			continue
		}
		if err != nil {
			return nil, err
		}
		found = true
		scanner := bufio.NewScanner(file)
		scanner.Buffer(make([]byte, 64<<10), 4<<20)
		for scanner.Scan() {
			lines = append(lines, scanner.Text())
			if len(lines) > 2*n {
				lines = append(lines[:0], lines[len(lines)-n:]...)
			}
		}
		err = scanner.Err()
		file.Close()
		if err != nil {
			return nil, err
		}
	}
	if !found {
		return nil, fs.ErrNotExist
	}
	if len(lines) > n {
		lines = lines[len(lines)-n:]
	}
	return lines, nil
}

// follow prints what is appended to path until ctx ends, starting at its
// current end and reopening it after a rotation.
func follow(ctx context.Context, path string, out io.Writer, poll time.Duration) error {
	var file *os.File
	var info os.FileInfo
	var offset int64
	open := func(fromEnd bool) {
		f, err := os.Open(path)
		if err != nil {
			return
		}
		st, err := f.Stat()
		if err != nil {
			f.Close()
			return
		}
		file, info, offset = f, st, 0
		if fromEnd {
			offset = st.Size()
		}
	}
	open(true)
	defer func() {
		if file != nil {
			file.Close()
		}
	}()
	ticker := time.NewTicker(poll)
	defer ticker.Stop()
	buffer := make([]byte, 32<<10)
	var partial string
	for {
		if file != nil {
			for {
				n, err := file.ReadAt(buffer, offset)
				if n > 0 {
					offset += int64(n)
					text := partial + string(buffer[:n])
					cut := strings.LastIndexByte(text, '\n')
					if cut < 0 {
						partial = text
					} else {
						io.WriteString(out, Redact(text[:cut+1]))
						partial = text[cut+1:]
					}
				}
				if err != nil || n == 0 {
					break
				}
			}
			// A rotation replaces the file; a truncation shrinks it.
			if current, err := os.Stat(path); err == nil && (!os.SameFile(info, current) || current.Size() < offset) {
				file.Close()
				file = nil
				open(false)
			}
		} else {
			open(false)
		}
		select {
		case <-ctx.Done():
			if partial != "" {
				io.WriteString(out, Redact(partial)+"\n")
			}
			return nil
		case <-ticker.C:
		}
	}
}
