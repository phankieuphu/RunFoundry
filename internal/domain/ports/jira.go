package ports

import (
	"context"

	"ai-workflow-runner/internal/domain/entity"
)

// Jira reads from and writes to Jira as the user its credentials belong to.
// It never transitions, edits or deletes. Errors meant for the user wrap
// entity.ErrJiraUnavailable when credentials are missing or rejected.
type Jira interface {
	// Configured returns nil when credentials are set, without calling Jira.
	Configured() error
	// Account returns the user the credentials belong to.
	Account(ctx context.Context) (entity.JiraAccount, error)
	// Projects lists the projects the user can see, sorted by key.
	Projects(ctx context.Context) ([]entity.JiraProject, error)
	// ReadIssue returns an issue as Markdown: its details, description and
	// recent comments, for a later prompt.
	ReadIssue(ctx context.Context, key string) (string, error)
	// CreateIssue creates an issue in project.
	CreateIssue(ctx context.Context, project string, issue entity.NewJiraIssue) (entity.JiraCreated, error)
	// FindIssue returns a recent issue the user reported in project with
	// exactly this summary, so a retried step does not create it twice.
	FindIssue(ctx context.Context, project, summary string) (entity.JiraCreated, bool, error)
	// AddComment comments on issue key.
	AddComment(ctx context.Context, key, body string) (entity.JiraCreated, error)
	// FindComment returns a recent comment by the user on issue key with
	// exactly this body, so a retried step does not comment twice.
	FindComment(ctx context.Context, key, body string) (entity.JiraCreated, bool, error)
}
