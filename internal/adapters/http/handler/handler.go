// Package handler serves the JSON API under /api and the Vue app for every
// other path.
package handler

import (
	"context"
	"io/fs"
	"net/http"
	"strings"
	"time"

	"runfoundry/internal/adapters/localsession"
	"runfoundry/internal/domain/entity"
	"runfoundry/internal/domain/ports"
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
	// Library is optional; nil leaves out the /api/skills and /api/scripts
	// endpoints.
	Library ports.Library
	// GitHub is optional; nil leaves out the /api/github endpoints.
	GitHub ports.GitHub
	// Jira is optional; nil leaves out the /api/jira endpoints.
	Jira ports.Jira
	Live bool
	// AuthToken, when non-empty, protects all /api/* endpoints with Bearer auth.
	AuthToken string
	// LocalSessionKey authenticates the local OS user's browser when there
	// is no AuthToken (see localsession). Without either, no request has a
	// principal: preferences and supervision answer 401.
	LocalSessionKey []byte
	// ProviderStatus optionally overrides live provider health checks (used in tests).
	ProviderStatus func(context.Context) []ports.ProviderStatus
	// Profiles is optional; nil leaves out the /api/profiles endpoints.
	// ProfileStatus checks a provider's sign-in under a profile.
	Profiles      ProfileManager
	ProfileStatus func(context.Context, entity.ProviderProfile) ports.ProfileStatus
	// Signal is optional; nil leaves out the /api/integrations/signal
	// endpoints. In demo mode it must not send (signal.DryRun).
	Signal ports.Signal
	// Models and Preferences are optional; nil leaves out /api/models and
	// /api/preferences/model, and runs then ignore modelId.
	Models      ports.ModelCatalog
	Preferences ports.ModelPreferenceService
	// Supervision is optional; nil leaves out the /api/runs/{id}/supervise
	// and /api/runs/{id}/supervision endpoints.
	Supervision ports.SupervisionService
	// Executions is optional; nil leaves out supervise mode: chat policies,
	// /api/supervision/validate and the /api/runs/{id}/supervision/
	// execution, decisions and commands endpoints.
	Executions ports.SupervisedExecutionService
	// SupervisionMetrics records live event delivery; Metrics, when set, is
	// served at GET /api/metrics (behind the auth token like all of /api).
	SupervisionMetrics ports.SupervisionMetrics
	Metrics            http.Handler
	// FullAccess reports that provider CLIs run without sandbox or
	// permission checks; /api/info shows it.
	FullAccess bool
	// UI holds the built Vue app (index.html and assets/); nil serves only /api.
	UI fs.FS
	// Identity, with AuthMode multi_user, replaces the legacy credentials
	// with individual users and personal tokens and enforces the route
	// permissions (see routeRules). Nil keeps the legacy modes.
	Identity ports.IdentityService
	// AuthMode is reported by GET /api/auth/mode in the legacy modes.
	AuthMode entity.AuthMode
}

// routeMux records the patterns it serves, so the route permission
// inventory can be checked against them.
type routeMux struct {
	*http.ServeMux
	patterns []string
}

func (m *routeMux) HandleFunc(pattern string, handler func(http.ResponseWriter, *http.Request)) {
	m.patterns = append(m.patterns, pattern)
	m.ServeMux.HandleFunc(pattern, handler)
}

func (m *routeMux) Handle(pattern string, handler http.Handler) {
	m.patterns = append(m.patterns, pattern)
	m.ServeMux.Handle(pattern, handler)
}

type handler struct {
	draftAgent     func(context.Context, string, string) (string, error)
	service        ports.RunService
	workflows      ports.WorkflowService
	chats          ports.ChatService
	library        ports.Library
	github         ports.GitHub
	jira           ports.Jira
	signal         ports.Signal
	live           bool
	fullAccess     bool
	models         ports.ModelCatalog
	preferences    ports.ModelPreferenceService
	supervision    ports.SupervisionService
	executions     ports.SupervisedExecutionService
	metrics        ports.SupervisionMetrics
	providerStatus func(context.Context) []ports.ProviderStatus
	profiles       ProfileManager
	profileCheck   profileCheck
	identity       ports.IdentityService
	mode           entity.AuthMode
	// routes are the registered patterns.
	routes []string
}

// New returns the app handler. Requests must use host as their Host header.
func New(host string, options Options) http.Handler {
	_, served := newHandler(host, options)
	return served
}

func newHandler(host string, options Options) (*handler, http.Handler) {
	h := &handler{
		draftAgent:     options.DraftAgent,
		service:        options.Runs,
		workflows:      options.Workflows,
		chats:          options.Chats,
		library:        options.Library,
		github:         options.GitHub,
		jira:           options.Jira,
		signal:         options.Signal,
		live:           options.Live,
		fullAccess:     options.FullAccess,
		models:         options.Models,
		preferences:    options.Preferences,
		supervision:    options.Supervision,
		executions:     options.Executions,
		metrics:        options.SupervisionMetrics,
		providerStatus: options.ProviderStatus,
		profiles:       options.Profiles,
		profileCheck:   options.ProfileStatus,
		mode:           options.AuthMode,
	}
	multiUser := options.Identity != nil && options.Identity.Mode() == entity.AuthModeMultiUser
	if multiUser {
		h.identity = options.Identity
	}
	if h.mode == "" {
		h.mode = entity.AuthModeLocal
		if options.AuthToken != "" {
			h.mode = entity.AuthModeSharedToken
		}
	}

	mux := &routeMux{ServeMux: http.NewServeMux()}
	mux.HandleFunc("GET /api/auth/mode", h.getAuthMode)
	mux.HandleFunc("GET /api/auth/me", h.getMe)
	if multiUser {
		mux.HandleFunc("POST /api/auth/login", h.login)
		mux.HandleFunc("POST /api/auth/logout", h.logout)
		mux.HandleFunc("POST /api/auth/setup", h.completeSetup)
		mux.HandleFunc("POST /api/auth/reset", h.completeSetup)
		mux.HandleFunc("PUT /api/auth/password", h.changePassword)
		mux.HandleFunc("GET /api/auth/sessions", h.listSessions)
		mux.HandleFunc("DELETE /api/auth/sessions/{id}", h.revokeSession)
		mux.HandleFunc("GET /api/auth/tokens", h.listTokens)
		mux.HandleFunc("POST /api/auth/tokens", h.createToken)
		mux.HandleFunc("DELETE /api/auth/tokens/{id}", h.revokeToken)
		mux.HandleFunc("GET /api/users", h.listUsers)
		mux.HandleFunc("POST /api/users", h.createUser)
		mux.HandleFunc("GET /api/users/{id}", h.getUser)
		mux.HandleFunc("PATCH /api/users/{id}", h.updateUser)
		mux.HandleFunc("POST /api/users/{id}/password-reset", h.issuePasswordReset)
		mux.HandleFunc("POST /api/users/{id}/revoke-sessions", h.revokeUserSessions)
		mux.HandleFunc("GET /api/roles", listRoles)
		mux.HandleFunc("GET /api/security/audit", h.listAudit)
	}
	mux.HandleFunc("GET /api/info", h.info)
	mux.HandleFunc("GET /api/providers", h.listProviders)
	mux.HandleFunc("GET /api/agent-setup/detect", h.detectAgentSetup)
	mux.HandleFunc("GET /api/integrations", h.listIntegrations)
	mux.HandleFunc("GET /api/artifacts", h.listArtifacts)
	if h.workflows != nil {
		mux.HandleFunc("GET /api/workflows", h.listWorkflows)
		mux.HandleFunc("POST /api/workflows", h.createWorkflow)
		mux.HandleFunc("POST /api/workflows/draft", h.draftWorkflow)
		mux.HandleFunc("GET /api/workflows/{id}", h.getWorkflow)
		mux.HandleFunc("DELETE /api/workflows/{id}", h.deleteWorkflow)
		mux.HandleFunc("GET /api/workflows/{id}/definition", h.getWorkflowDefinition)
		mux.HandleFunc("GET /api/workflows/{id}/estimates", h.getEstimates)
		mux.HandleFunc("PUT /api/workflows/{id}/definition", h.updateWorkflowDefinition)
		mux.HandleFunc("POST /api/runs/{id}/fixes/promote", h.promoteRunFixes)
	}
	mux.HandleFunc("GET /api/folders", listFolders)
	if h.profiles != nil {
		mux.HandleFunc("GET /api/profiles", h.listProfiles)
		mux.HandleFunc("PUT /api/profiles/{provider}/{name}", h.saveProfile)
		mux.HandleFunc("DELETE /api/profiles/{provider}/{name}", h.deleteProfile)
		mux.HandleFunc("GET /api/profiles/{provider}/{name}/status", h.profileStatus)
	}
	if h.github != nil {
		mux.HandleFunc("GET /api/github/account", h.githubAccount)
		mux.HandleFunc("GET /api/github/accounts", h.githubAccounts)
		mux.HandleFunc("GET /api/github/owners", h.githubOwners)
		mux.HandleFunc("GET /api/github/repos", h.githubRepositories)
		mux.HandleFunc("GET /api/github/pulls", h.githubPullRequests)
	}
	if h.jira != nil {
		mux.HandleFunc("GET /api/jira/account", h.jiraAccount)
		mux.HandleFunc("GET /api/jira/projects", h.jiraProjects)
	}
	if h.signal != nil {
		mux.HandleFunc("GET /api/integrations/signal/status", h.signalStatus)
		mux.HandleFunc("GET /api/integrations/signal/groups", h.signalGroups)
		mux.HandleFunc("POST /api/integrations/signal/test", h.signalTest)
	}
	if options.Library != nil {
		mux.HandleFunc("GET /api/skills", h.listSkills)
		mux.HandleFunc("GET /api/skills/{name}", h.getSkill)
		mux.HandleFunc("PUT /api/skills/{name}", h.saveSkill)
		mux.HandleFunc("DELETE /api/skills/{name}", h.deleteSkill)
		mux.HandleFunc("GET /api/scripts", h.listScripts)
		mux.HandleFunc("GET /api/scripts/{name}", h.getScript)
		mux.HandleFunc("PUT /api/scripts/{name}", h.saveScript)
		mux.HandleFunc("DELETE /api/scripts/{name}", h.deleteScript)
	}
	mux.HandleFunc("GET /api/runs", h.listRuns)
	mux.HandleFunc("POST /api/runs", h.startRun)
	mux.HandleFunc("GET /api/runs/{id}", h.getRun)
	mux.HandleFunc("POST /api/runs/{id}/cancel", h.cancelRun)
	mux.HandleFunc("POST /api/runs/{id}/pause", h.pauseRun)
	mux.HandleFunc("POST /api/runs/{id}/resume", h.resumeRun)
	mux.HandleFunc("POST /api/runs/{id}/retry", h.retryRun)
	mux.HandleFunc("POST /api/runs/{id}/continue", h.continueRun)
	mux.HandleFunc("POST /api/runs/{id}/revise", h.reviseStep)
	mux.HandleFunc("GET /api/runs/{id}/events", h.runEvents)
	mux.HandleFunc("GET /api/runs/{id}/export", h.exportRun)
	if h.models != nil {
		mux.HandleFunc("GET /api/models", h.listModels)
	}
	if h.preferences != nil {
		mux.HandleFunc("GET /api/preferences/model", h.getModelPreference)
		mux.HandleFunc("PUT /api/preferences/model", h.setModelPreference)
		mux.HandleFunc("DELETE /api/preferences/model", h.clearModelPreference)
	}
	if h.supervision != nil {
		mux.HandleFunc("POST /api/runs/{id}/supervise", h.supervise)
		mux.HandleFunc("GET /api/runs/{id}/supervision", h.getSupervision)
		mux.HandleFunc("POST /api/runs/{id}/supervision/retry", h.retrySupervision)
	}
	if options.Metrics != nil {
		mux.Handle("GET /api/metrics", options.Metrics)
	}
	if h.metrics == nil {
		h.metrics = ports.NopSupervisionMetrics{}
	}
	if h.executions != nil {
		mux.HandleFunc("POST /api/supervision/validate", h.validateSupervision)
		mux.HandleFunc("GET /api/runs/{id}/supervision/execution", h.getExecution)
		mux.HandleFunc("GET /api/runs/{id}/supervision/decisions", h.listDecisions)
		mux.HandleFunc("POST /api/runs/{id}/supervision/commands", h.executionCommand)
		if h.supervision == nil {
			// Starting a supervised execution of an existing run needs the
			// supervise endpoint even without activation sessions.
			mux.HandleFunc("POST /api/runs/{id}/supervise", h.supervise)
		}
	}
	if h.chats != nil {
		mux.HandleFunc("GET /api/chats", h.listChats)
		mux.HandleFunc("POST /api/chats", h.createChat)
		mux.HandleFunc("GET /api/chats/{id}", h.getChat)
		mux.HandleFunc("GET /api/chats/{id}/events", h.chatEvents)
		mux.HandleFunc("POST /api/chats/{id}/messages", h.sendMessage)
		mux.HandleFunc("POST /api/chats/{id}/cancel", h.cancelReply)
		mux.HandleFunc("PUT /api/chats/{id}/run", h.linkChatRun)
		mux.HandleFunc("DELETE /api/chats/{id}/run", h.linkChatRun)
		if h.executions != nil {
			mux.HandleFunc("GET /api/chats/{id}/supervision", h.getChatSupervision)
			mux.HandleFunc("PUT /api/chats/{id}/supervision", h.putChatSupervision)
		}
	}
	mux.HandleFunc("/api/", func(w http.ResponseWriter, r *http.Request) {
		writeError(w, http.StatusNotFound, "unknown API endpoint")
	})
	mux.Handle("/", newStatic(options.UI))

	// Browser-initiated mutations must come from the app's own origin; the
	// principal is derived only after the token is checked.
	var protected http.Handler
	if multiUser {
		// Legacy credentials grant nothing here: no shared token, no
		// local session sign-in.
		protected = http.NewCrossOriginProtection().Handler(h.withIdentity(mux.ServeMux))
	} else {
		if options.AuthToken == "" && len(options.LocalSessionKey) > 0 {
			mux.HandleFunc("GET "+localsession.LoginPath, localLogin(options.LocalSessionKey, time.Now))
		}
		protected = http.NewCrossOriginProtection().Handler(requireAuthToken(options.AuthToken,
			withPrincipal(options.AuthToken, options.LocalSessionKey, withLegacyPrincipal(mux.ServeMux))))
	}
	h.routes = mux.patterns
	return h, http.HandlerFunc(func(w http.ResponseWriter, r *http.Request) {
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
