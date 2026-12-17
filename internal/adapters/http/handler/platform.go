package handler

import (
	"context"
	"crypto/subtle"
	"net/http"
	"runtime"
	"strings"
	"time"

	"runfoundry/internal/adapters/aiprovider"
	"runfoundry/internal/domain/entity"
	"runfoundry/internal/domain/ports"
)

type integrationStatusJSON struct {
	ID          string `json:"id"`
	Name        string `json:"name"`
	Kind        string `json:"kind"`
	Description string `json:"description"`
	Implemented bool   `json:"implemented"`
	Connected   bool   `json:"connected"`
	Account     string `json:"account,omitempty"`
	Mode        string `json:"mode,omitempty"`
	Error       string `json:"error,omitempty"`
}

type artifactSummaryJSON struct {
	ID          string    `json:"id"`
	RunID       string    `json:"runId"`
	Workflow    string    `json:"workflow"`
	Name        string    `json:"name"`
	ContentType string    `json:"contentType"`
	Created     time.Time `json:"created"`
	DownloadURL string    `json:"downloadUrl"`
}

type agentSetupDetectJSON struct {
	OS        string                 `json:"os"`
	Arch      string                 `json:"arch"`
	Platform  string                 `json:"platform"`
	Live      bool                   `json:"live"`
	CheckedAt time.Time              `json:"checkedAt"`
	Providers []ports.ProviderStatus `json:"providers"`
}

func normalizePlatform(goos string) string {
	switch goos {
	case "darwin":
		return "macos"
	case "windows":
		return "windows"
	default:
		return "linux"
	}
}

func (h *handler) listProviders(w http.ResponseWriter, r *http.Request) {
	if h.providerStatus != nil {
		writeJSON(w, http.StatusOK, h.providerStatus(r.Context()))
		return
	}
	writeJSON(w, http.StatusOK, aiprovider.CheckCatalog(r.Context(), h.live))
}

func (h *handler) detectAgentSetup(w http.ResponseWriter, r *http.Request) {
	var providers []ports.ProviderStatus
	if h.providerStatus != nil {
		providers = h.providerStatus(r.Context())
	} else {
		// Always probe local CLIs so setup detection reports real host readiness
		// even when the server is running in demo mode.
		providers = aiprovider.CheckCatalog(r.Context(), true)
	}
	writeJSON(w, http.StatusOK, agentSetupDetectJSON{
		OS:        runtime.GOOS,
		Arch:      runtime.GOARCH,
		Platform:  normalizePlatform(runtime.GOOS),
		Live:      h.live,
		CheckedAt: time.Now().UTC(),
		Providers: providers,
	})
}

func (h *handler) listIntegrations(w http.ResponseWriter, r *http.Request) {
	mode := "demo"
	if h.live {
		mode = "live"
	}
	items := make([]integrationStatusJSON, 0, 4)

	ghItem := integrationStatusJSON{
		ID:          "github",
		Name:        "GitHub CLI",
		Kind:        "scm",
		Description: "Read pull requests, open issues, and create pull requests using your signed-in gh CLI session.",
		Implemented: true,
		Mode:        mode,
	}
	if h.github != nil {
		ctx, cancel := context.WithTimeout(r.Context(), 5*time.Second)
		acc, err := h.github.Account(ctx)
		cancel()
		if err != nil {
			ghItem.Error = err.Error()
		} else {
			ghItem.Connected = true
			ghItem.Account = acc.Login
		}
	}
	items = append(items, ghItem)

	jiraItem := integrationStatusJSON{
		ID:          "jira",
		Name:        "Jira Cloud",
		Kind:        "issue-tracker",
		Description: "Read Jira issues, create tickets, and post comments using JIRA_URL, JIRA_EMAIL, and JIRA_API_TOKEN.",
		Implemented: true,
		Mode:        mode,
	}
	if h.jira != nil {
		ctx, cancel := context.WithTimeout(r.Context(), 5*time.Second)
		acc, err := h.jira.Account(ctx)
		cancel()
		if err != nil {
			jiraItem.Error = err.Error()
		} else {
			jiraItem.Connected = true
			jiraItem.Account = acc.Name
		}
	}
	items = append(items, jiraItem)

	if h.signal != nil {
		signalItem := integrationStatusJSON{
			ID:          "signal",
			Name:        "Signal (signal-cli)",
			Kind:        "messaging",
			Description: "Send workflow notifications through an externally managed signal-cli daemon, using SIGNAL_CLI_URL and SIGNAL_CLI_ACCOUNT.",
			Implemented: true,
			Mode:        mode,
		}
		err := h.signal.Configured()
		if err == nil {
			ctx, cancel := context.WithTimeout(r.Context(), 5*time.Second)
			err = h.signal.Check(ctx)
			cancel()
		}
		if err != nil {
			signalItem.Error = err.Error()
		} else {
			signalItem.Connected = true
			signalItem.Account = entity.MaskSignalAccount(h.signal.Account())
		}
		items = append(items, signalItem)
	}

	items = append(items, integrationStatusJSON{
		ID:          "webhooks",
		Name:        "Webhooks & Triggers",
		Kind:        "trigger",
		Description: "Trigger workflows automatically from inbound GitHub/Jira webhooks or cron schedules (planned).",
		Implemented: false,
	})

	writeJSON(w, http.StatusOK, items)
}

func (h *handler) listArtifacts(w http.ResponseWriter, r *http.Request) {
	runs, err := h.service.List()
	if err != nil {
		actionError(w, err)
		return
	}
	artifacts := make([]artifactSummaryJSON, 0)
	for _, run := range runs {
		if run.State != entity.Succeeded {
			continue
		}
		artifacts = append(artifacts, artifactSummaryJSON{
			ID:          run.ID + "-markdown",
			RunID:       run.ID,
			Workflow:    run.Definition.ID,
			Name:        run.Definition.ID + ".md",
			ContentType: "text/markdown",
			Created:     run.Created,
			DownloadURL: "/api/runs/" + run.ID + "/export",
		})
	}
	writeJSON(w, http.StatusOK, artifacts)
}

// requireAuthToken enforces constant-time bearer/header token validation on
// /api/* requests when an auth token is configured.
func requireAuthToken(expected string, next http.Handler) http.Handler {
	if expected == "" {
		return next
	}
	expectedBytes := []byte(expected)
	return http.HandlerFunc(func(w http.ResponseWriter, r *http.Request) {
		if !strings.HasPrefix(r.URL.Path, "/api/") {
			next.ServeHTTP(w, r)
			return
		}
		token := strings.TrimSpace(r.Header.Get("X-RunFoundry-Token"))
		if token == "" {
			auth := r.Header.Get("Authorization")
			if len(auth) > 7 && strings.EqualFold(auth[:7], "Bearer ") {
				token = strings.TrimSpace(auth[7:])
			}
		}
		if subtle.ConstantTimeCompare([]byte(token), expectedBytes) != 1 {
			w.Header().Set("WWW-Authenticate", `Bearer realm="RunFoundry"`)
			writeError(w, http.StatusUnauthorized, "unauthorized: valid bearer token required")
			return
		}
		next.ServeHTTP(w, r)
	})
}

var _ = ports.ProviderStatus{}
