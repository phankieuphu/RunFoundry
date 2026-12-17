package handler

import (
	"context"
	"fmt"
	"net/http"
	"strconv"
	"strings"
	"time"

	"runfoundry/internal/domain/entity"
	"runfoundry/internal/domain/ports"
)

// The GitHub endpoints serve the workspace picker. They use the signed-in gh
// CLI; when it is missing or signed out they answer 503 with what to do.

// githubTimeout bounds one gh call made for the picker.
const githubTimeout = 30 * time.Second

// githubPageSize is how many repositories one page of the picker shows.
const githubPageSize = 30

type githubAccountJSON struct {
	Login  string `json:"login"`
	Active bool   `json:"active,omitempty"`
}

// githubContext bounds a gh call and makes it act as ?account= when given.
func githubContext(r *http.Request) (context.Context, context.CancelFunc, error) {
	account := r.URL.Query().Get("account")
	if account != "" && !entity.ValidGitHubOwner(account) {
		return nil, nil, fmt.Errorf("%w: %q is not a GitHub login", entity.ErrInvalid, account)
	}
	ctx, cancel := context.WithTimeout(r.Context(), githubTimeout)
	return ports.WithGitHubAccount(ctx, account), cancel, nil
}

func (h *handler) githubAccounts(w http.ResponseWriter, r *http.Request) {
	ctx, cancel := context.WithTimeout(r.Context(), githubTimeout)
	defer cancel()
	accounts, err := h.github.Accounts(ctx)
	if err != nil {
		actionError(w, err)
		return
	}
	result := make([]githubAccountJSON, len(accounts))
	for i, account := range accounts {
		result[i] = githubAccountJSON{Login: account.Login, Active: account.Active}
	}
	writeJSON(w, http.StatusOK, result)
}

type repositoryJSON struct {
	FullName    string    `json:"fullName"`
	Description string    `json:"description"`
	Private     bool      `json:"private"`
	Updated     time.Time `json:"updated"`
}

type repositoryPageJSON struct {
	Repositories []repositoryJSON `json:"repositories"`
	// Total counts the repositories matching the search, on every page.
	Total int `json:"total"`
	Page  int `json:"page"`
	// PageSize is how many repositories a full page holds.
	PageSize int `json:"pageSize"`
}

type pullRequestJSON struct {
	Number  int       `json:"number"`
	Title   string    `json:"title"`
	Author  string    `json:"author"`
	Draft   bool      `json:"draft"`
	Updated time.Time `json:"updated"`
}

func (h *handler) githubAccount(w http.ResponseWriter, r *http.Request) {
	ctx, cancel := context.WithTimeout(r.Context(), githubTimeout)
	defer cancel()
	account, err := h.github.Account(ctx)
	if err != nil {
		actionError(w, err)
		return
	}
	writeJSON(w, http.StatusOK, githubAccountJSON{Login: account.Login})
}

func (h *handler) githubOwners(w http.ResponseWriter, r *http.Request) {
	ctx, cancel, err := githubContext(r)
	if err != nil {
		actionError(w, err)
		return
	}
	defer cancel()
	owners, err := h.github.Owners(ctx)
	if err != nil {
		actionError(w, err)
		return
	}
	writeJSON(w, http.StatusOK, owners)
}

// githubRepositories lists ?owner= repositories (the signed-in user by
// default), filtered by ?q= and split into pages by ?page= (from 1).
func (h *handler) githubRepositories(w http.ResponseWriter, r *http.Request) {
	query := r.URL.Query()
	page, err := strconv.Atoi(query.Get("page"))
	if query.Get("page") == "" {
		page, err = 1, nil
	}
	if err != nil || page < 1 {
		writeError(w, http.StatusBadRequest, "page must be a positive number")
		return
	}
	ctx, cancel, err := githubContext(r)
	if err != nil {
		actionError(w, err)
		return
	}
	defer cancel()
	repos, err := h.github.Repositories(ctx, query.Get("owner"))
	if err != nil {
		actionError(w, err)
		return
	}
	search := strings.ToLower(strings.TrimSpace(query.Get("q")))
	matches := make([]repositoryJSON, 0, len(repos))
	for _, repo := range repos {
		if search == "" || strings.Contains(strings.ToLower(repo.FullName+" "+repo.Description), search) {
			matches = append(matches, repositoryJSON{FullName: repo.FullName, Description: repo.Description, Private: repo.Private, Updated: repo.Updated})
		}
	}
	start := min((page-1)*githubPageSize, len(matches))
	end := min(start+githubPageSize, len(matches))
	writeJSON(w, http.StatusOK, repositoryPageJSON{Repositories: matches[start:end], Total: len(matches), Page: page, PageSize: githubPageSize})
}

// githubPullRequests lists the open pull requests of ?repo=, so the run form
// can suggest a number.
func (h *handler) githubPullRequests(w http.ResponseWriter, r *http.Request) {
	repo := r.URL.Query().Get("repo")
	if !entity.ValidGitHubRepo(repo) {
		writeError(w, http.StatusBadRequest, "repo must look like owner/name")
		return
	}
	ctx, cancel := context.WithTimeout(r.Context(), githubTimeout)
	defer cancel()
	pulls, err := h.github.PullRequests(ctx, repo)
	if err != nil {
		actionError(w, err)
		return
	}
	result := make([]pullRequestJSON, len(pulls))
	for i, pr := range pulls {
		result[i] = pullRequestJSON{Number: pr.Number, Title: pr.Title, Author: pr.Author, Draft: pr.Draft, Updated: pr.Updated}
	}
	writeJSON(w, http.StatusOK, result)
}
