// Package handler serves the JSON API under /api and the Vue app for every
// other path.
package handler

import (
	"context"
	"io/fs"
	"net/http"
	"strings"

	"ai-workflow-runner/internal/domain/ports"
)

// img-src and media-src allow remote https/http and data/blob URLs so chat
// messages can render inline images, audio, and video alongside Pico's SVG data URLs.
const contentSecurityPolicy = "default-src 'self'; img-src 'self' data: blob: https: http:; media-src 'self' data: blob: https: http:; connect-src 'self'; frame-ancestors 'none'; base-uri 'none'"

// Options holds what the handler serves.
type Options struct {
	Runs ports.RunService
	// Workflows is optional; nil leaves out the /api/workflows endpoints.
	Workflows  ports.WorkflowService
	DraftAgent func(context.Context, string, string) (string, error)
	// Chats is optional; nil leaves out the /api/chats endpoints.
	Chats ports.ChatService
	// GitHub is optional; nil leaves out the /api/github endpoints.
	GitHub ports.GitHub
	// Jira is optional; nil leaves out the /api/jira endpoints.
	Jira ports.Jira
	Live bool
	// UI holds the built Vue app (index.html and assets/); nil serves only /api.
	UI fs.FS
}

type handler struct {
	draftAgent func(context.Context, string, string) (string, error)
	service    ports.RunService
	workflows  ports.WorkflowService
	chats      ports.ChatService
	github     ports.GitHub
	jira       ports.Jira
	live       bool
}

// New returns the app handler. Requests must use host as their Host header.
func New(host string, options Options) http.Handler {
	h := &handler{draftAgent: options.DraftAgent, service: options.Runs, workflows: options.Workflows, chats: options.Chats, github: options.GitHub, jira: options.Jira, live: options.Live}

	mux := http.NewServeMux()
	mux.HandleFunc("GET /api/info", h.info)
	if h.workflows != nil {
		mux.HandleFunc("GET /api/workflows", h.listWorkflows)
		mux.HandleFunc("POST /api/workflows", h.createWorkflow)
		mux.HandleFunc("POST /api/workflows/draft", h.draftWorkflow)
		mux.HandleFunc("GET /api/workflows/{id}", h.getWorkflow)
		mux.HandleFunc("DELETE /api/workflows/{id}", h.deleteWorkflow)
		mux.HandleFunc("GET /api/workflows/{id}/definition", h.getWorkflowDefinition)
		mux.HandleFunc("PUT /api/workflows/{id}/definition", h.updateWorkflowDefinition)
	}
	mux.HandleFunc("GET /api/folders", listFolders)
	if h.github != nil {
		mux.HandleFunc("GET /api/github/account", h.githubAccount)
		mux.HandleFunc("GET /api/github/owners", h.githubOwners)
		mux.HandleFunc("GET /api/github/repos", h.githubRepositories)
		mux.HandleFunc("GET /api/github/pulls", h.githubPullRequests)
	}
	if h.jira != nil {
		mux.HandleFunc("GET /api/jira/account", h.jiraAccount)
		mux.HandleFunc("GET /api/jira/projects", h.jiraProjects)
	}
	mux.HandleFunc("GET /api/runs", h.listRuns)
	mux.HandleFunc("POST /api/runs", h.startRun)
	mux.HandleFunc("GET /api/runs/{id}", h.getRun)
	mux.HandleFunc("POST /api/runs/{id}/cancel", h.cancelRun)
	mux.HandleFunc("POST /api/runs/{id}/retry", h.retryRun)
	mux.HandleFunc("POST /api/runs/{id}/continue", h.continueRun)
	mux.HandleFunc("GET /api/runs/{id}/events", h.runEvents)
	mux.HandleFunc("GET /api/runs/{id}/export", h.exportRun)
	if h.chats != nil {
		mux.HandleFunc("GET /api/chats", h.listChats)
		mux.HandleFunc("POST /api/chats", h.createChat)
		mux.HandleFunc("GET /api/chats/{id}", h.getChat)
		mux.HandleFunc("GET /api/chats/{id}/events", h.chatEvents)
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
