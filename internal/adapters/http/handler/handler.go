// Package handler serves the JSON API under /api and the Vue app for every
// other path.
package handler

import (
	"io/fs"
	"net/http"
	"sort"
	"strings"
	"sync"

	"ai-workflow-runner/internal/domain/entity"
	"ai-workflow-runner/internal/domain/ports"
)

// img-src allows data: because Pico CSS draws its spinner and form icons as
// inline SVG data URLs.
const contentSecurityPolicy = "default-src 'self'; img-src 'self' data:; connect-src 'self'; frame-ancestors 'none'; base-uri 'none'"

// Options holds what the handler serves.
type Options struct {
	Runs             ports.RunService
	Definitions      map[string]entity.Definition
	SaveWorkflowEdit func(string, []byte) error
	// Chats is optional; nil leaves out the /api/chats endpoints.
	Chats ports.ChatService
	Live  bool
	// UI holds the built Vue app (index.html and assets/); nil serves only /api.
	UI fs.FS
}

type handler struct {
	mu               sync.RWMutex
	saveWorkflowEdit func(string, []byte) error
	service          ports.RunService
	chats            ports.ChatService
	definitions      map[string]entity.Definition
	names            []string
	live             bool
}

// New returns the app handler. Requests must use host as their Host header.
func New(host string, options Options) http.Handler {
	h := &handler{saveWorkflowEdit: options.SaveWorkflowEdit, service: options.Runs, chats: options.Chats, definitions: options.Definitions, live: options.Live}
	for name := range h.definitions {
		h.names = append(h.names, name)
	}
	sort.Strings(h.names)

	mux := http.NewServeMux()
	mux.HandleFunc("GET /api/info", h.info)
	mux.HandleFunc("GET /api/workflows", h.listWorkflows)
	mux.HandleFunc("POST /api/workflows", h.updateWorkflowDefinition)
	mux.HandleFunc("GET /api/workflows/{id}", h.getWorkflow)
	mux.HandleFunc("GET /api/workflows/{id}/definition", h.getWorkflowDefinition)
	mux.HandleFunc("PUT /api/workflows/{id}/definition", h.updateWorkflowDefinition)
	mux.HandleFunc("GET /api/runs", h.listRuns)
	mux.HandleFunc("POST /api/runs", h.startRun)
	mux.HandleFunc("GET /api/runs/{id}", h.getRun)
	mux.HandleFunc("POST /api/runs/{id}/cancel", h.cancelRun)
	mux.HandleFunc("POST /api/runs/{id}/retry", h.retryRun)
	mux.HandleFunc("GET /api/runs/{id}/export", h.exportRun)
	if h.chats != nil {
		mux.HandleFunc("GET /api/chats", h.listChats)
		mux.HandleFunc("POST /api/chats", h.createChat)
		mux.HandleFunc("GET /api/chats/{id}", h.getChat)
		mux.HandleFunc("POST /api/chats/{id}/messages", h.sendMessage)
		mux.HandleFunc("POST /api/chats/{id}/cancel", h.cancelReply)
	}
	mux.HandleFunc("/api/", func(w http.ResponseWriter, r *http.Request) {
		writeError(w, http.StatusNotFound, "unknown API endpoint")
	})
	mux.Handle("/", newStatic(options.UI))

	protected := http.NewCrossOriginProtection().Handler(mux)
	return http.HandlerFunc(func(w http.ResponseWriter, r *http.Request) {
		if r.Host != host {
			http.Error(w, "unexpected host", http.StatusForbidden)
			return
		}
		w.Header().Set("X-Content-Type-Options", "nosniff")
		w.Header().Set("Content-Security-Policy", contentSecurityPolicy)
		if strings.HasPrefix(r.URL.Path, "/api/") {
			w.Header().Set("Cache-Control", "no-store")
		}
		protected.ServeHTTP(w, r)
	})
}
