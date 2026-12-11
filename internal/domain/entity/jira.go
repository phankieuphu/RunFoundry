package entity

import (
	"regexp"
	"strings"
)

var (
	jiraProjectKey = regexp.MustCompile(`^[A-Z][A-Z0-9_]{0,49}$`)
	jiraIssueKey   = regexp.MustCompile(`^[A-Z][A-Z0-9_]{0,49}-[1-9][0-9]{0,9}$`)
)

// ValidJiraProject reports whether key is a Jira project key, such as "ABC".
func ValidJiraProject(key string) bool { return jiraProjectKey.MatchString(key) }

// ValidJiraIssue reports whether key is a Jira issue key, such as "ABC-123".
func ValidJiraIssue(key string) bool { return jiraIssueKey.MatchString(key) }

// NormalizeJiraKey trims a project or issue key and makes it upper case, as
// Jira shows it.
func NormalizeJiraKey(key string) string { return strings.ToUpper(strings.TrimSpace(key)) }

// JiraTarget returns the project a Jira step creates in and the issue it
// reads or comments on in this run: the step's own values first, then the
// run's.
func (r Run) JiraTarget(step Step) (project, issue string) {
	project, issue = step.Project, step.Issue
	if project == "" {
		project = r.JiraProject
	}
	if issue == "" {
		issue = r.JiraIssues[step.ID]
	}
	return project, issue
}

// JiraAccount is the user the Jira credentials belong to.
type JiraAccount struct {
	// Name is the display name; ID the account ID (Cloud) or user name.
	Name string
	ID   string
	// Site is the Jira address, such as https://example.atlassian.net.
	Site string
}

// JiraProject is a project the Jira user can see.
type JiraProject struct {
	Key  string
	Name string
}

// NewJiraIssue is an issue for a step to create.
type NewJiraIssue struct {
	Summary     string
	Description string
	// Type is the issue type name, such as "Task" or "Bug".
	Type   string
	Labels []string
}

// JiraCreated is an issue or comment a step created or found.
type JiraCreated struct {
	// Key is the issue's key; for a comment, the commented issue's.
	Key string
	URL string
	// Existing is true when an earlier attempt created it, so it was not
	// created again.
	Existing bool
	// DryRun is true in demo mode, where nothing is created.
	DryRun bool
}
