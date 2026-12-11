package handler

import (
	"errors"
	"io/fs"
	"net/http"
	"os"
	"path/filepath"
	"slices"
	"strings"
)

// maxFolders bounds one listing; a folder with more subfolders shows the
// first ones by name and says the list was cut.
const maxFolders = 1000

type folderJSON struct {
	Name string `json:"name"`
	Path string `json:"path"`
}

type folderListJSON struct {
	// Path is the absolute folder listed; Parent is empty at the root.
	Path    string       `json:"path"`
	Parent  string       `json:"parent,omitempty"`
	Home    string       `json:"home"`
	Folders []folderJSON `json:"folders"`
	// Truncated is true when only the first maxFolders were returned.
	Truncated bool `json:"truncated,omitempty"`
}

// listFolders serves the workspace picker: the subfolders of ?path= (the
// home folder by default). It lists folder names only, never files or their
// contents, and skips hidden folders. The server already refuses requests
// for other hosts, so other sites cannot read the listing.
func listFolders(w http.ResponseWriter, r *http.Request) {
	home, err := os.UserHomeDir()
	if err != nil {
		home = string(filepath.Separator)
	}
	path := strings.TrimSpace(r.URL.Query().Get("path"))
	switch {
	case path == "" || path == "~":
		path = home
	case strings.HasPrefix(path, "~/"):
		path = filepath.Join(home, path[2:])
	}
	if !filepath.IsAbs(path) {
		writeError(w, http.StatusBadRequest, "enter an absolute folder path, such as "+home)
		return
	}
	path = filepath.Clean(path)
	entries, err := os.ReadDir(path)
	switch {
	case errors.Is(err, fs.ErrNotExist):
		writeError(w, http.StatusNotFound, "folder "+path+" does not exist")
		return
	case errors.Is(err, fs.ErrPermission):
		writeError(w, http.StatusForbidden, "folder "+path+" cannot be read; check its permissions")
		return
	case err != nil:
		if info, statErr := os.Stat(path); statErr == nil && !info.IsDir() {
			writeError(w, http.StatusBadRequest, path+" is a file, not a folder")
			return
		}
		writeError(w, http.StatusBadRequest, "folder "+path+" cannot be listed")
		return
	}
	list := folderListJSON{Path: path, Home: home, Folders: []folderJSON{}}
	if parent := filepath.Dir(path); parent != path {
		list.Parent = parent
	}
	for _, entry := range entries {
		if strings.HasPrefix(entry.Name(), ".") {
			continue
		}
		child := filepath.Join(path, entry.Name())
		isDir := entry.IsDir()
		if entry.Type()&fs.ModeSymlink != 0 {
			info, err := os.Stat(child) // Follow links to folders.
			isDir = err == nil && info.IsDir()
		}
		if !isDir {
			continue
		}
		if len(list.Folders) == maxFolders {
			list.Truncated = true
			break
		}
		list.Folders = append(list.Folders, folderJSON{Name: entry.Name(), Path: child})
	}
	slices.SortFunc(list.Folders, func(a, b folderJSON) int {
		return strings.Compare(strings.ToLower(a.Name), strings.ToLower(b.Name))
	})
	writeJSON(w, http.StatusOK, list)
}
