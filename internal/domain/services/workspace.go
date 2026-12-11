package services

import (
	"errors"
	"fmt"
	"io"
	"io/fs"
	"os"
	"path/filepath"
	"strings"

	"ai-workflow-runner/internal/domain/entity"
)

// ResolveWorkspace turns a folder path from the user into the absolute,
// cleaned path stored on a run, and checks it is a readable directory. A
// leading ~ is the home folder. An empty path means no workspace.
func ResolveWorkspace(path string) (string, error) {
	path = strings.TrimSpace(path)
	if path == "" {
		return "", nil
	}
	if path == "~" || strings.HasPrefix(path, "~/") {
		home, err := os.UserHomeDir()
		if err != nil {
			return "", fmt.Errorf("%w: cannot find the home folder for %q", entity.ErrInvalid, path)
		}
		path = filepath.Join(home, strings.TrimPrefix(path, "~"))
	}
	if !filepath.IsAbs(path) {
		return "", fmt.Errorf("%w: workspace must be an absolute folder path, got %q", entity.ErrInvalid, path)
	}
	path = filepath.Clean(path)
	if err := checkWorkspace(path); err != nil {
		return "", fmt.Errorf("%w: %v", entity.ErrInvalid, err)
	}
	return path, nil
}

// workspaceError refuses to resume a run whose folder is gone. It is an
// entity.ErrState, but its message is only what the user can do about it.
type workspaceError struct{ cause error }

func (e workspaceError) Error() string {
	return e.cause.Error() + ". Restore the folder, or start a new run with another workspace"
}

func (e workspaceError) Is(target error) bool { return target == entity.ErrState }

// checkWorkspace reports, in words a user can act on, why path cannot be used.
func checkWorkspace(path string) error {
	info, err := os.Stat(path)
	switch {
	case errors.Is(err, fs.ErrNotExist):
		return fmt.Errorf("workspace folder %s does not exist; it may have been moved or deleted", path)
	case errors.Is(err, fs.ErrPermission):
		return fmt.Errorf("workspace folder %s cannot be accessed; check its permissions", path)
	case err != nil:
		return fmt.Errorf("workspace folder %s cannot be used: %v", path, err)
	case !info.IsDir():
		return fmt.Errorf("workspace %s is a file, not a folder", path)
	}
	folder, err := os.Open(path)
	if err == nil {
		_, err = folder.ReadDir(1)
		folder.Close()
	}
	if err != nil && !errors.Is(err, io.EOF) {
		return fmt.Errorf("workspace folder %s cannot be read; check its permissions", path)
	}
	return nil
}
