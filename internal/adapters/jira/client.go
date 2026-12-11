// Package jira reads from and writes to Jira through its REST API, with
// credentials from the environment. It never transitions, edits or deletes
// anything.
package jira

import (
	"bytes"
	"context"
	"encoding/json"
	"errors"
	"fmt"
	"io"
	"net/http"
	"net/url"
	"os"
	"slices"
	"strings"
	"time"
	"unicode/utf8"

	"ai-workflow-runner/internal/domain/entity"
	"ai-workflow-runner/internal/domain/ports"
)

const (
	// maxResponseBytes bounds one Jira response.
	maxResponseBytes = 8 << 20
	// maxDescriptionBytes bounds the description in an issue read by a step,
	// so later prompts stay under entity.MaxPromptBytes.
	maxDescriptionBytes = 100 << 10
	// maxCommentBytes bounds each comment in an issue read.
	maxCommentBytes = 20 << 10
	// maxComments is how many of the newest comments an issue read includes.
	maxComments = 30
	// maxProjects bounds one project listing.
	maxProjects = 1000
	// recentIssues is how far back a retried step looks for the issue its
	// earlier attempt created.
	recentIssues = "-7d"
)

// The environment variables that configure Jira.
const (
	EnvURL   = "JIRA_URL"
	EnvEmail = "JIRA_EMAIL"
	EnvToken = "JIRA_API_TOKEN"
)

// setupHelp tells the user how to connect Jira.
const setupHelp = "set " + EnvURL + " (such as https://your-site.atlassian.net), " + EnvEmail + " and " + EnvToken +
	" (create one at https://id.atlassian.com/manage-profile/security/api-tokens), then restart the app"

// Client implements ports.Jira with the Jira REST API. Jira Cloud uses an
// email and API token; without an email, the token is sent as a Data Center
// personal access token.
type Client struct {
	site  string
	email string
	token string
	http  *http.Client
}

var _ ports.Jira = Client{}

// FromEnv reads JIRA_URL, JIRA_EMAIL and JIRA_API_TOKEN. A missing value is
// reported when Jira is used, not here.
func FromEnv() Client {
	return New(os.Getenv(EnvURL), os.Getenv(EnvEmail), os.Getenv(EnvToken))
}

// New returns a client for the Jira site at siteURL.
func New(siteURL, email, token string) Client {
	return Client{
		site:  strings.TrimRight(strings.TrimSpace(siteURL), "/"),
		email: strings.TrimSpace(email),
		token: strings.TrimSpace(token),
		http:  &http.Client{Timeout: 60 * time.Second},
	}
}

func (c Client) Configured() error {
	if c.site == "" || c.token == "" {
		return fmt.Errorf("%w: Jira is not connected; %s", entity.ErrJiraUnavailable, setupHelp)
	}
	site, err := url.Parse(c.site)
	if err != nil || site.Host == "" || site.User != nil || site.RawQuery != "" ||
		(site.Scheme != "https" && !(site.Scheme == "http" && isLoopback(site.Hostname()))) {
		return fmt.Errorf("%w: %s must be an https address such as https://your-site.atlassian.net", entity.ErrJiraUnavailable, EnvURL)
	}
	return nil
}

func isLoopback(host string) bool {
	return host == "localhost" || host == "127.0.0.1" || host == "::1"
}

type user struct {
	AccountID   string `json:"accountId"`
	Name        string `json:"name"`
	DisplayName string `json:"displayName"`
}

// id is the account ID on Cloud and the user name on Data Center.
func (u user) id() string {
	if u.AccountID != "" {
		return u.AccountID
	}
	return u.Name
}

func (c Client) Account(ctx context.Context) (entity.JiraAccount, error) {
	var me user
	if err := c.call(ctx, http.MethodGet, "/rest/api/2/myself", nil, &me); err != nil {
		return entity.JiraAccount{}, err
	}
	return entity.JiraAccount{Name: me.DisplayName, ID: me.id(), Site: c.site}, nil
}

type project struct {
	Key  string `json:"key"`
	Name string `json:"name"`
}

func (c Client) Projects(ctx context.Context) ([]entity.JiraProject, error) {
	var projects []entity.JiraProject
	for start := 0; start < maxProjects; {
		var page struct {
			Values []project `json:"values"`
			IsLast bool      `json:"isLast"`
		}
		query := url.Values{"startAt": {fmt.Sprint(start)}, "maxResults": {"50"}, "orderBy": {"key"}}
		err := c.call(ctx, http.MethodGet, "/rest/api/2/project/search?"+query.Encode(), nil, &page)
		if start == 0 && isStatus(err, http.StatusNotFound) {
			// Data Center has no paged search; it lists every project at once.
			var all []project
			if err := c.call(ctx, http.MethodGet, "/rest/api/2/project", nil, &all); err != nil {
				return nil, err
			}
			page.Values, page.IsLast = all, true
		} else if err != nil {
			return nil, err
		}
		for _, p := range page.Values {
			projects = append(projects, entity.JiraProject{Key: p.Key, Name: p.Name})
		}
		if page.IsLast || len(page.Values) == 0 {
			break
		}
		start += len(page.Values)
	}
	slices.SortFunc(projects, func(a, b entity.JiraProject) int { return strings.Compare(a.Key, b.Key) })
	if len(projects) > maxProjects {
		projects = projects[:maxProjects]
	}
	return projects, nil
}

type comment struct {
	ID      string `json:"id"`
	Author  user   `json:"author"`
	Body    string `json:"body"`
	Created string `json:"created"`
}

type issue struct {
	Key    string `json:"key"`
	Fields struct {
		Summary     string `json:"summary"`
		Description string `json:"description"`
		Status      struct {
			Name string `json:"name"`
		} `json:"status"`
		IssueType struct {
			Name string `json:"name"`
		} `json:"issuetype"`
		Priority *struct {
			Name string `json:"name"`
		} `json:"priority"`
		Assignee *user     `json:"assignee"`
		Reporter *user     `json:"reporter"`
		Labels   []string  `json:"labels"`
		Created  string    `json:"created"`
		Updated  string    `json:"updated"`
		Project  project   `json:"project"`
		Comment  *comments `json:"comment"`
	} `json:"fields"`
}

type comments struct {
	Comments []comment `json:"comments"`
	Total    int       `json:"total"`
}

func (c Client) ReadIssue(ctx context.Context, key string) (string, error) {
	if !entity.ValidJiraIssue(key) {
		return "", fmt.Errorf("%w: %q is not a Jira issue key", entity.ErrInvalid, key)
	}
	var found issue
	fields := "summary,description,status,issuetype,priority,assignee,reporter,labels,created,updated,project"
	if err := c.call(ctx, http.MethodGet, "/rest/api/2/issue/"+key+"?fields="+fields, nil, &found); err != nil {
		return "", issueError(err, key)
	}
	recent, total, err := c.recentComments(ctx, key)
	if err != nil {
		return "", issueError(err, key)
	}
	return c.formatIssue(found, recent, total), nil
}

// recentComments returns the newest comments on issue key, oldest first, and
// how many the issue has in all.
func (c Client) recentComments(ctx context.Context, key string) ([]comment, int, error) {
	fetch := func(query url.Values) (comments, error) {
		var page comments
		query.Set("maxResults", fmt.Sprint(maxComments))
		err := c.call(ctx, http.MethodGet, "/rest/api/2/issue/"+key+"/comment?"+query.Encode(), nil, &page)
		return page, err
	}
	page, err := fetch(url.Values{"orderBy": {"-created"}})
	if err != nil {
		return nil, 0, err
	}
	list := page.Comments
	if len(list) > 1 && list[0].Created < list[len(list)-1].Created {
		// Data Center ignores orderBy and lists oldest first: fetch the last page.
		if page.Total > len(list) {
			if page, err = fetch(url.Values{"startAt": {fmt.Sprint(page.Total - maxComments)}}); err != nil {
				return nil, 0, err
			}
			list = page.Comments
		}
	} else {
		slices.Reverse(list)
	}
	if len(list) > maxComments {
		list = list[len(list)-maxComments:]
	}
	return list, page.Total, nil
}

func (c Client) formatIssue(found issue, recent []comment, total int) string {
	f := found.Fields
	var b strings.Builder
	fmt.Fprintf(&b, "# %s: %s\n\n", found.Key, f.Summary)
	fmt.Fprintf(&b, "- **URL:** %s\n", c.browseURL(found.Key))
	fmt.Fprintf(&b, "- **Project:** %s (%s)\n", f.Project.Name, f.Project.Key)
	fmt.Fprintf(&b, "- **Type:** %s\n- **Status:** %s\n", f.IssueType.Name, f.Status.Name)
	if f.Priority != nil && f.Priority.Name != "" {
		fmt.Fprintf(&b, "- **Priority:** %s\n", f.Priority.Name)
	}
	fmt.Fprintf(&b, "- **Assignee:** %s\n", userName(f.Assignee, "Unassigned"))
	fmt.Fprintf(&b, "- **Reporter:** %s\n", userName(f.Reporter, "Unknown"))
	if len(f.Labels) > 0 {
		fmt.Fprintf(&b, "- **Labels:** %s\n", strings.Join(f.Labels, ", "))
	}
	fmt.Fprintf(&b, "- **Created:** %s\n- **Updated:** %s\n", f.Created, f.Updated)
	b.WriteString("\n## Description\n\n")
	if strings.TrimSpace(f.Description) == "" {
		b.WriteString("_No description._\n")
	} else {
		b.WriteString(capText(f.Description, maxDescriptionBytes) + "\n")
	}
	fmt.Fprintf(&b, "\n## Comments (%d)\n", total)
	if total > len(recent) {
		fmt.Fprintf(&b, "\n_Showing the newest %d._\n", len(recent))
	}
	for _, item := range recent {
		fmt.Fprintf(&b, "\n### %s, %s\n\n%s\n", userName(&item.Author, "Unknown"), item.Created, capText(item.Body, maxCommentBytes))
	}
	return b.String()
}

func userName(u *user, fallback string) string {
	if u == nil || u.DisplayName == "" {
		return fallback
	}
	return u.DisplayName
}

// capText cuts s to at most limit bytes on a character boundary.
func capText(s string, limit int) string {
	s = strings.TrimSpace(s)
	if len(s) <= limit {
		return s
	}
	cut := limit
	for cut > 0 && !utf8.RuneStart(s[cut]) {
		cut--
	}
	return s[:cut] + "\n\n_(Cut: the full text is longer.)_"
}

func (c Client) CreateIssue(ctx context.Context, projectKey string, issue entity.NewJiraIssue) (entity.JiraCreated, error) {
	if !entity.ValidJiraProject(projectKey) {
		return entity.JiraCreated{}, fmt.Errorf("%w: %q is not a Jira project key", entity.ErrInvalid, projectKey)
	}
	fields := map[string]any{
		"project":   map[string]string{"key": projectKey},
		"summary":   issue.Summary,
		"issuetype": map[string]string{"name": issue.Type},
	}
	if issue.Description != "" {
		fields["description"] = issue.Description
	}
	if len(issue.Labels) > 0 {
		fields["labels"] = issue.Labels
	}
	var created struct {
		Key string `json:"key"`
	}
	if err := c.call(ctx, http.MethodPost, "/rest/api/2/issue", map[string]any{"fields": fields}, &created); err != nil {
		if isStatus(err, http.StatusNotFound) {
			return entity.JiraCreated{}, fmt.Errorf("Jira project %s was not found, or you cannot create issues in it", projectKey)
		}
		return entity.JiraCreated{}, err
	}
	return entity.JiraCreated{Key: created.Key, URL: c.browseURL(created.Key)}, nil
}

func (c Client) FindIssue(ctx context.Context, projectKey, summary string) (entity.JiraCreated, bool, error) {
	if !entity.ValidJiraProject(projectKey) {
		return entity.JiraCreated{}, false, fmt.Errorf("%w: %q is not a Jira project key", entity.ErrInvalid, projectKey)
	}
	// Compare summaries here: JQL text search matches words, not exact text.
	jql := fmt.Sprintf(`project = "%s" AND reporter = currentUser() AND created >= %s ORDER BY created DESC`, projectKey, recentIssues)
	var page struct {
		Issues []struct {
			Key    string `json:"key"`
			Fields struct {
				Summary string `json:"summary"`
			} `json:"fields"`
		} `json:"issues"`
	}
	request := map[string]any{"jql": jql, "fields": []string{"summary"}, "maxResults": 100}
	err := c.call(ctx, http.MethodPost, "/rest/api/3/search/jql", request, &page)
	if isStatus(err, http.StatusNotFound) {
		// Data Center has only the older search.
		err = c.call(ctx, http.MethodPost, "/rest/api/2/search", request, &page)
	}
	if err != nil {
		return entity.JiraCreated{}, false, err
	}
	for _, found := range page.Issues {
		if found.Fields.Summary == summary {
			return entity.JiraCreated{Key: found.Key, URL: c.browseURL(found.Key)}, true, nil
		}
	}
	return entity.JiraCreated{}, false, nil
}

func (c Client) AddComment(ctx context.Context, key, body string) (entity.JiraCreated, error) {
	if !entity.ValidJiraIssue(key) {
		return entity.JiraCreated{}, fmt.Errorf("%w: %q is not a Jira issue key", entity.ErrInvalid, key)
	}
	var created comment
	if err := c.call(ctx, http.MethodPost, "/rest/api/2/issue/"+key+"/comment", map[string]string{"body": body}, &created); err != nil {
		return entity.JiraCreated{}, issueError(err, key)
	}
	return entity.JiraCreated{Key: key, URL: c.commentURL(key, created.ID)}, nil
}

func (c Client) FindComment(ctx context.Context, key, body string) (entity.JiraCreated, bool, error) {
	if !entity.ValidJiraIssue(key) {
		return entity.JiraCreated{}, false, fmt.Errorf("%w: %q is not a Jira issue key", entity.ErrInvalid, key)
	}
	account, err := c.Account(ctx)
	if err != nil {
		return entity.JiraCreated{}, false, err
	}
	recent, _, err := c.recentComments(ctx, key)
	if err != nil {
		return entity.JiraCreated{}, false, issueError(err, key)
	}
	want := strings.TrimSpace(body)
	for _, item := range recent {
		if item.Author.id() == account.ID && strings.TrimSpace(item.Body) == want {
			return entity.JiraCreated{Key: key, URL: c.commentURL(key, item.ID)}, true, nil
		}
	}
	return entity.JiraCreated{}, false, nil
}

func (c Client) browseURL(key string) string { return c.site + "/browse/" + key }

func (c Client) commentURL(key, id string) string {
	if id == "" {
		return c.browseURL(key)
	}
	return c.browseURL(key) + "?focusedCommentId=" + url.QueryEscape(id)
}

// statusError is a Jira response with an unexpected status.
type statusError struct {
	status  int
	message string
}

func (e statusError) Error() string { return e.message }

func isStatus(err error, status int) bool {
	var s statusError
	return errors.As(err, &s) && s.status == status
}

// issueError says which issue was missing instead of Jira's generic text.
func issueError(err error, key string) error {
	if isStatus(err, http.StatusNotFound) {
		return fmt.Errorf("Jira issue %s was not found, or you cannot see it", key)
	}
	return err
}

// call sends one request to Jira and decodes the JSON answer into out.
func (c Client) call(ctx context.Context, method, path string, body, out any) error {
	if err := c.Configured(); err != nil {
		return err
	}
	var payload io.Reader
	if body != nil {
		data, err := json.Marshal(body)
		if err != nil {
			return err
		}
		payload = bytes.NewReader(data)
	}
	request, err := http.NewRequestWithContext(ctx, method, c.site+path, payload)
	if err != nil {
		return err
	}
	request.Header.Set("Accept", "application/json")
	if body != nil {
		request.Header.Set("Content-Type", "application/json")
	}
	if c.email != "" {
		request.SetBasicAuth(c.email, c.token)
	} else {
		request.Header.Set("Authorization", "Bearer "+c.token)
	}
	response, err := c.http.Do(request)
	if err != nil {
		if ctx.Err() != nil {
			return ctx.Err()
		}
		// The error names the URL, never the credentials.
		return fmt.Errorf("could not reach Jira at %s: %w", c.site, errors.Unwrap(err))
	}
	defer response.Body.Close()
	data, err := io.ReadAll(io.LimitReader(response.Body, maxResponseBytes+1))
	if err != nil {
		return fmt.Errorf("read Jira response: %w", err)
	}
	if len(data) > maxResponseBytes {
		return fmt.Errorf("Jira response exceeds %d MiB", maxResponseBytes>>20)
	}
	if response.StatusCode < 200 || response.StatusCode > 299 {
		return c.responseError(response.StatusCode, data)
	}
	if out == nil {
		return nil
	}
	if err := json.Unmarshal(data, out); err != nil {
		return fmt.Errorf("Jira returned an unexpected answer: %w", err)
	}
	return nil
}

func (c Client) responseError(status int, data []byte) error {
	switch status {
	case http.StatusUnauthorized:
		return fmt.Errorf("%w: Jira at %s did not accept the credentials; check %s and %s", entity.ErrJiraUnavailable, c.site, EnvEmail, EnvToken)
	case http.StatusForbidden:
		return statusError{status, "Jira refused: your account lacks permission for this"}
	case http.StatusTooManyRequests:
		return statusError{status, "Jira is limiting requests; wait a minute and retry"}
	}
	var detail struct {
		ErrorMessages []string          `json:"errorMessages"`
		Errors        map[string]string `json:"errors"`
	}
	var parts []string
	if json.Unmarshal(data, &detail) == nil {
		parts = append(parts, detail.ErrorMessages...)
		keys := make([]string, 0, len(detail.Errors))
		for key := range detail.Errors {
			keys = append(keys, key)
		}
		slices.Sort(keys)
		for _, key := range keys {
			parts = append(parts, key+": "+detail.Errors[key])
		}
	}
	message := fmt.Sprintf("Jira answered %d %s", status, http.StatusText(status))
	if len(parts) > 0 {
		message += ": " + capText(strings.Join(parts, "; "), 1000)
	}
	return statusError{status, message}
}
