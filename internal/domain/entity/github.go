package entity

import (
	"regexp"
	"time"
)

// RunInput is what the user supplies when starting a run: the brief and
// where the run works. The workflow says what to do; these say where.
type RunInput struct {
	Brief string
	// Workspace is an optional local folder for agent steps.
	Workspace string
	// GitHubRepo is an optional "owner/name" for GitHub steps.
	GitHubRepo string
	// PullRequests maps GitHub step IDs to pull request numbers.
	PullRequests map[string]int
	// JiraProject is an optional project key for Jira steps that create.
	JiraProject string
	// JiraIssues maps Jira step IDs to the issue keys they work on.
	JiraIssues map[string]string
	// GitHubAccount is the gh login the run uses; empty uses gh's active
	// account.
	GitHubAccount string
	// Profiles maps a provider to the profile its steps run as.
	Profiles map[string]string
	// SignalGroups maps Signal step IDs to base64 group IDs.
	SignalGroups map[string]string
	// SignalAllowWrites confirms that Signal steps may really send; it
	// counts only while the app runs live.
	SignalAllowWrites bool
	// Supervise turns the supervisor on for the run. Unsupervised turns it
	// off, even when the workflow has one or it is on by default.
	Supervise    bool
	Unsupervised bool
	// Hold stores the run paused before any step starts, instead of
	// launching it: the caller attaches what must be in place first (a
	// supervised execution) and then calls Resume, or Cancel to discard it.
	Hold bool
	// Model is the validated model chosen for the run; nil keeps each
	// step's own model or its provider's default.
	Model *ModelSelection
}

// GitHubTarget returns the repository a GitHub step uses in this run and, for
// read_pull_request, the pull request number: the step's own values first,
// then the run's.
func (r Run) GitHubTarget(step Step) (repo string, number int) {
	repo, number = step.Repo, step.Number
	if repo == "" {
		repo = r.GitHubRepo
	}
	if number == 0 {
		number = r.PullRequests[step.ID]
	}
	return repo, number
}

var (
	githubOwner = regexp.MustCompile(`^[A-Za-z0-9](?:[A-Za-z0-9-]{0,38})$`)
	githubRepo  = regexp.MustCompile(`^[A-Za-z0-9](?:[A-Za-z0-9-]{0,38})/[A-Za-z0-9._-]{1,100}$`)
)

// ValidGitHubOwner reports whether owner is a GitHub user or organization name.
func ValidGitHubOwner(owner string) bool { return githubOwner.MatchString(owner) }

// ValidGitHubRepo reports whether repo has the form "owner/name".
func ValidGitHubRepo(repo string) bool { return githubRepo.MatchString(repo) }

// GitHubAccount is the signed-in GitHub CLI user.
type GitHubAccount struct {
	Login string
	// Active is true for the account gh uses when none is chosen.
	Active bool
}

// Repository is a GitHub repository the signed-in user can see.
type Repository struct {
	FullName    string
	Description string
	Private     bool
	Updated     time.Time
}

// NewIssue is an issue for a step to create.
type NewIssue struct {
	Title  string
	Body   string
	Labels []string
}

// NewPullRequest is a pull request for a step to create from a pushed branch.
type NewPullRequest struct {
	Title  string
	Body   string
	Head   string
	Base   string
	Draft  bool
	Labels []string
}

// Created is an issue or pull request a step created or found.
type Created struct {
	Number int
	URL    string
	// Existing is true when it was already there, from an earlier attempt,
	// and was not created again.
	Existing bool
	// DryRun is true in demo mode, where nothing is created.
	DryRun bool
}

// PullRequestSummary is one entry of a repository's open pull requests.
type PullRequestSummary struct {
	Number  int
	Title   string
	Author  string
	Draft   bool
	Updated time.Time
}
