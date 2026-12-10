package handler

import (
	"io/fs"
	"net/http"
	"path"
	"strings"
)

const notBuilt = "UI not built, run `make web-build`, or `make web-dev` and open http://localhost:5173\n"

// newStatic serves files from ui. Paths that are not files get index.html, so
// Vue Router can handle client-side routes such as /runs/{id}.
func newStatic(ui fs.FS) http.Handler {
	if ui == nil {
		ui = emptyFS{}
	}
	files := http.FileServerFS(ui)
	return http.HandlerFunc(func(w http.ResponseWriter, r *http.Request) {
		if r.Method != http.MethodGet && r.Method != http.MethodHead {
			w.Header().Set("Allow", "GET, HEAD")
			http.Error(w, "method not allowed", http.StatusMethodNotAllowed)
			return
		}
		name := strings.TrimPrefix(path.Clean(r.URL.Path), "/")
		if info, err := fs.Stat(ui, name); err == nil && !info.IsDir() && name != "index.html" {
			if strings.HasPrefix(name, "assets/") {
				// Vite puts a content hash in every asset file name.
				w.Header().Set("Cache-Control", "public, max-age=31536000, immutable")
			}
			files.ServeHTTP(w, r)
			return
		}
		// Only extensionless paths are app routes. A missing asset or file
		// (an old hashed bundle, favicon.ico) must 404, not get index.html,
		// or the browser reports a misleading MIME type error.
		if path.Ext(name) != "" && name != "index.html" {
			http.NotFound(w, r)
			return
		}
		index, err := fs.ReadFile(ui, "index.html")
		if err != nil {
			http.Error(w, notBuilt, http.StatusNotFound)
			return
		}
		w.Header().Set("Cache-Control", "no-cache")
		w.Header().Set("Content-Type", "text/html; charset=utf-8")
		w.Write(index)
	})
}

type emptyFS struct{}

func (emptyFS) Open(string) (fs.File, error) { return nil, fs.ErrNotExist }
