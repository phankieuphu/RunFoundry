package handler

import (
	"context"
	"errors"
	"net/http"
	"time"

	"ai-workflow-runner/internal/domain/entity"
)

// The Jira endpoints serve the run form. Without credentials they answer 503
// with how to connect Jira; other Jira failures answer 502 with Jira's
// reason, which never includes the credentials.

// jiraTimeout bounds one Jira call made for the run form.
const jiraTimeout = 30 * time.Second

type jiraAccountJSON struct {
	Name string `json:"name"`
	Site string `json:"site"`
}

type jiraProjectJSON struct {
	Key  string `json:"key"`
	Name string `json:"name"`
}

func (h *handler) jiraAccount(w http.ResponseWriter, r *http.Request) {
	ctx, cancel := context.WithTimeout(r.Context(), jiraTimeout)
	defer cancel()
	account, err := h.jira.Account(ctx)
	if err != nil {
		jiraError(w, err)
		return
	}
	writeJSON(w, http.StatusOK, jiraAccountJSON{Name: account.Name, Site: account.Site})
}

func (h *handler) jiraProjects(w http.ResponseWriter, r *http.Request) {
	ctx, cancel := context.WithTimeout(r.Context(), jiraTimeout)
	defer cancel()
	projects, err := h.jira.Projects(ctx)
	if err != nil {
		jiraError(w, err)
		return
	}
	result := make([]jiraProjectJSON, len(projects))
	for i, project := range projects {
		result[i] = jiraProjectJSON{Key: project.Key, Name: project.Name}
	}
	writeJSON(w, http.StatusOK, result)
}

func jiraError(w http.ResponseWriter, err error) {
	switch {
	case errors.Is(err, entity.ErrJiraUnavailable):
		writeError(w, http.StatusServiceUnavailable, err.Error())
	case errors.Is(err, context.DeadlineExceeded):
		writeError(w, http.StatusGatewayTimeout, "Jira did not answer in time")
	default:
		writeError(w, http.StatusBadGateway, err.Error())
	}
}
