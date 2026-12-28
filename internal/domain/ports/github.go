package ports

import (
	"context"

	"runfoundry/internal/domain/entity"
)

// GitHub reads from and writes to GitHub as the signed-in CLI user. It never
// merges, closes or deletes. Errors meant for the
// user wrap entity.ErrGitHubUnavailable when the CLI is missing or signed out.
type GitHub interface {
	// Account returns the signed-in user: the account on ctx
	// (WithGitHubAccount), or gh's active account.
	Account(ctx context.Context) (entity.GitHubAccount, error)
	// Accounts lists every account signed in to gh for github.com.
	Accounts(ctx context.Context) ([]entity.GitHubAccount, error)
	// Token returns the token gh keeps for login, for agents' gh and git.
	Token(ctx context.Context, login string) (string, error)
	// Owners returns the signed-in user, then the organizations they belong to.
	Owners(ctx context.Context) ([]string, error)
	// Repositories lists repositories of owner, most recently updated first.
	// An empty owner means the signed-in user.
	Repositories(ctx context.Context, owner string) ([]entity.Repository, error)
	// Clone clones repo into dir, which must not exist yet. It works for an
	// empty repository too. Cloning only reads, so dry-run mode clones as well.
	Clone(ctx context.Context, repo, dir string) error
	// PullRequests lists the open pull requests of repo.
	PullRequests(ctx context.Context, repo string) ([]entity.PullRequestSummary, error)
	// ReadPullRequest returns a pull request as Markdown: its details,
	// description, changed files, comments and diff, for a later prompt.
	ReadPullRequest(ctx context.Context, repo string, number int) (string, error)
	// CreateIssue opens an issue.
	CreateIssue(ctx context.Context, repo string, issue entity.NewIssue) (entity.Created, error)
	// FindOpenIssue returns an open issue by the signed-in user with exactly
	// this title, so a retried step does not open the same issue twice.
	FindOpenIssue(ctx context.Context, repo, title string) (entity.Created, bool, error)
	// FindOpenPullRequest returns the open pull request from head into base
	// (empty base: into any branch), so a retried step verifies whether an
	// earlier attempt already opened it before writing again.
	FindOpenPullRequest(ctx context.Context, repo, head, base string) (entity.Created, bool, error)
	// CreatePullRequest opens a pull request. If one is already open for the
	// same head and base, it returns that one with Existing set.
	CreatePullRequest(ctx context.Context, repo string, pr entity.NewPullRequest) (entity.Created, error)
	// CloseIssue closes an issue; reason is "completed", "not planned", or empty.
	CloseIssue(ctx context.Context, repo string, issue entity.Created, reason string) (entity.Created, error)
	// ClosePullRequest closes a pull request without merging it.
	ClosePullRequest(ctx context.Context, repo string, pr entity.Created) (entity.Created, error)
}

type githubAccountKey struct{}

// WithGitHubAccount returns ctx asking GitHub calls to act as login instead
// of gh's active account. "" keeps the active account.
func WithGitHubAccount(ctx context.Context, login string) context.Context {
	if login == "" {
		return ctx
	}
	return context.WithValue(ctx, githubAccountKey{}, login)
}

// GitHubAccountOf returns the login set with WithGitHubAccount, or "".
func GitHubAccountOf(ctx context.Context) string {
	login, _ := ctx.Value(githubAccountKey{}).(string)
	return login
}
