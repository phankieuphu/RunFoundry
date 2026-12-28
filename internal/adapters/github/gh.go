// Package github reads from and writes to GitHub through the signed-in GitHub
// CLI (gh), so the app needs no token of its own. It never merges, closes or
// deletes anything.
package github

import (
	"bytes"
	"context"
	"encoding/json"
	"errors"
	"fmt"
	"os"
	"os/exec"
	"regexp"
	"slices"
	"strconv"
	"strings"
	"time"

	"runfoundry/internal/domain/entity"
	"runfoundry/internal/domain/ports"
)

const (
	// maxJSONBytes bounds one gh JSON response.
	maxJSONBytes = 8 << 20
	// maxDiffBytes bounds the diff in a pull request read by a step. Large
	// diffs are cut so later prompts stay under entity.MaxPromptBytes.
	maxDiffBytes = 200 << 10
	// maxFiles and maxComments bound the lists in a pull request read.
	maxFiles    = 300
	maxComments = 50
	// maxRepositories bounds one repository listing.
	maxRepositories = 1000
)

// CLI implements ports.GitHub with the gh command.
type CLI struct {
	binary string
}

func New() CLI { return CLI{binary: "gh"} }

func (c CLI) Account(ctx context.Context) (entity.GitHubAccount, error) {
	out, err := c.run(ctx, maxJSONBytes, "api", "user", "--jq", ".login")
	if err != nil {
		return entity.GitHubAccount{}, err
	}
	return entity.GitHubAccount{Login: strings.TrimSpace(string(out))}, nil
}

func (c CLI) Owners(ctx context.Context) ([]string, error) {
	account, err := c.Account(ctx)
	if err != nil {
		return nil, err
	}
	out, err := c.run(ctx, maxJSONBytes, "api", "user/orgs", "--paginate", "--jq", ".[].login")
	if err != nil {
		return nil, err
	}
	owners := []string{account.Login}
	for _, line := range strings.Split(string(out), "\n") {
		if org := strings.TrimSpace(line); org != "" && !slices.Contains(owners, org) {
			owners = append(owners, org)
		}
	}
	return owners, nil
}

func (c CLI) Repositories(ctx context.Context, owner string) ([]entity.Repository, error) {
	args := []string{"repo", "list"}
	if owner != "" {
		if !entity.ValidGitHubOwner(owner) {
			return nil, fmt.Errorf("%w: %q is not a GitHub user or organization name", entity.ErrInvalid, owner)
		}
		args = append(args, owner)
	}
	args = append(args, "--limit", strconv.Itoa(maxRepositories), "--json", "nameWithOwner,description,isPrivate,updatedAt")
	out, err := c.run(ctx, maxJSONBytes, args...)
	if err != nil {
		return nil, err
	}
	var listed []struct {
		NameWithOwner string
		Description   string
		IsPrivate     bool
		UpdatedAt     time.Time
	}
	if err := json.Unmarshal(out, &listed); err != nil {
		return nil, fmt.Errorf("read gh repo list: %w", err)
	}
	repos := make([]entity.Repository, len(listed))
	for i, repo := range listed {
		repos[i] = entity.Repository{FullName: repo.NameWithOwner, Description: repo.Description, Private: repo.IsPrivate, Updated: repo.UpdatedAt}
	}
	slices.SortStableFunc(repos, func(a, b entity.Repository) int { return b.Updated.Compare(a.Updated) })
	return repos, nil
}

func (c CLI) PullRequests(ctx context.Context, repo string) ([]entity.PullRequestSummary, error) {
	if err := checkRepo(repo); err != nil {
		return nil, err
	}
	out, err := c.run(ctx, maxJSONBytes, "pr", "list", "--repo", repo, "--state", "open", "--limit", "100",
		"--json", "number,title,author,isDraft,updatedAt")
	if err != nil {
		return nil, err
	}
	var listed []struct {
		Number    int
		Title     string
		Author    struct{ Login string }
		IsDraft   bool
		UpdatedAt time.Time
	}
	if err := json.Unmarshal(out, &listed); err != nil {
		return nil, fmt.Errorf("read gh pr list: %w", err)
	}
	pulls := make([]entity.PullRequestSummary, len(listed))
	for i, pr := range listed {
		pulls[i] = entity.PullRequestSummary{Number: pr.Number, Title: pr.Title, Author: pr.Author.Login, Draft: pr.IsDraft, Updated: pr.UpdatedAt}
	}
	return pulls, nil
}

func (c CLI) Clone(ctx context.Context, repo, dir string) error {
	if !entity.ValidGitHubRepo(repo) {
		return fmt.Errorf("%w: invalid repository %q", entity.ErrInvalid, repo)
	}
	_, err := c.run(ctx, maxJSONBytes, "repo", "clone", repo, dir, "--", "--quiet")
	return err
}

func (c CLI) ReadPullRequest(ctx context.Context, repo string, number int) (string, error) {
	if err := checkRepo(repo); err != nil {
		return "", err
	}
	if number <= 0 {
		return "", fmt.Errorf("%w: pull request number must be positive", entity.ErrInvalid)
	}
	id := strconv.Itoa(number)
	out, err := c.run(ctx, maxJSONBytes, "pr", "view", id, "--repo", repo, "--json",
		"number,title,url,state,isDraft,author,baseRefName,headRefName,body,additions,deletions,changedFiles,files,comments")
	switch {
	case err != nil && strings.Contains(err.Error(), "Could not resolve to a PullRequest"):
		return "", fmt.Errorf("pull request #%d was not found in %s", number, repo)
	case err != nil && strings.Contains(err.Error(), "Could not resolve to a Repository"):
		return "", fmt.Errorf("repository %s was not found, or the signed-in gh account cannot see it", repo)
	case err != nil:
		return "", err
	}
	var pr pullRequest
	if err := json.Unmarshal(out, &pr); err != nil {
		return "", fmt.Errorf("read gh pr view: %w", err)
	}
	diff, err := c.run(ctx, maxDiffBytes, "pr", "diff", id, "--repo", repo)
	truncated := errors.Is(err, errTooLarge)
	if err != nil && !truncated {
		return "", err
	}
	return formatPullRequest(repo, pr, string(diff), truncated), nil
}

// CloseIssue closes an issue. reason is "completed", "not planned", or empty.
func (c CLI) CloseIssue(ctx context.Context, repo string, issue entity.Created, reason string) (entity.Created, error) {
	if err := checkRepo(repo); err != nil {
		return entity.Created{}, err
	}
	args := []string{"issue", "close", strconv.Itoa(issue.Number), "--repo", repo}
	if reason != "" {
		args = append(args, "--reason", reason)
	}
	if _, err := c.run(ctx, maxJSONBytes, args...); err != nil {
		return entity.Created{}, writeError(err, repo)
	}
	if issue.URL == "" {
		issue.URL = fmt.Sprintf("https://github.com/%s/issues/%d", repo, issue.Number)
	}
	return issue, nil
}

// ClosePullRequest closes a pull request without merging it or deleting its branch.
func (c CLI) ClosePullRequest(ctx context.Context, repo string, pr entity.Created) (entity.Created, error) {
	if err := checkRepo(repo); err != nil {
		return entity.Created{}, err
	}
	if _, err := c.run(ctx, maxJSONBytes, "pr", "close", strconv.Itoa(pr.Number), "--repo", repo); err != nil {
		return entity.Created{}, writeError(err, repo)
	}
	if pr.URL == "" {
		pr.URL = fmt.Sprintf("https://github.com/%s/pull/%d", repo, pr.Number)
	}
	return pr, nil
}

type pullRequest struct {
	Number       int
	Title        string
	URL          string
	State        string
	IsDraft      bool
	Author       struct{ Login string }
	BaseRefName  string
	HeadRefName  string
	Body         string
	Additions    int
	Deletions    int
	ChangedFiles int
	Files        []struct {
		Path      string
		Additions int
		Deletions int
	}
	Comments []struct {
		Author    struct{ Login string }
		Body      string
		CreatedAt time.Time
	}
}

// formatPullRequest renders a pull request as Markdown for a later prompt.
func formatPullRequest(repo string, pr pullRequest, diff string, diffTruncated bool) string {
	var b strings.Builder
	fmt.Fprintf(&b, "# Pull request #%d: %s\n\n", pr.Number, pr.Title)
	fmt.Fprintf(&b, "- Repository: %s\n", repo)
	fmt.Fprintf(&b, "- URL: %s\n", pr.URL)
	state := pr.State
	if pr.IsDraft {
		state += " (draft)"
	}
	fmt.Fprintf(&b, "- State: %s\n", state)
	fmt.Fprintf(&b, "- Author: @%s\n", pr.Author.Login)
	fmt.Fprintf(&b, "- Branches: %s → %s\n", pr.HeadRefName, pr.BaseRefName)
	fmt.Fprintf(&b, "- Changes: +%d −%d in %d files\n", pr.Additions, pr.Deletions, pr.ChangedFiles)

	b.WriteString("\n## Description\n\n")
	if body := strings.TrimSpace(pr.Body); body != "" {
		b.WriteString(body + "\n")
	} else {
		b.WriteString("(no description)\n")
	}

	b.WriteString("\n## Changed files\n\n")
	for i, file := range pr.Files {
		if i == maxFiles {
			fmt.Fprintf(&b, "- …and %d more\n", len(pr.Files)-maxFiles)
			break
		}
		fmt.Fprintf(&b, "- `%s` (+%d −%d)\n", file.Path, file.Additions, file.Deletions)
	}
	if len(pr.Files) == 0 {
		b.WriteString("(none)\n")
	}

	if len(pr.Comments) > 0 {
		b.WriteString("\n## Comments\n")
		for i, comment := range pr.Comments {
			if i == maxComments {
				fmt.Fprintf(&b, "\n…and %d more comments\n", len(pr.Comments)-maxComments)
				break
			}
			fmt.Fprintf(&b, "\n### @%s, %s\n\n%s\n", comment.Author.Login, comment.CreatedAt.Format("2006-01-02"), strings.TrimSpace(comment.Body))
		}
	}

	b.WriteString("\n## Diff\n\n")
	if strings.TrimSpace(diff) == "" {
		b.WriteString("(empty)\n")
		return b.String()
	}
	// The fence must be longer than any backtick run inside the diff.
	fence := "```"
	for strings.Contains(diff, fence) {
		fence += "`"
	}
	fmt.Fprintf(&b, "%sdiff\n%s", fence, diff)
	if !strings.HasSuffix(diff, "\n") {
		b.WriteString("\n")
	}
	b.WriteString(fence + "\n")
	if diffTruncated {
		fmt.Fprintf(&b, "\n(The diff was cut at %d KiB. Read the full diff at %s/files.)\n", maxDiffBytes>>10, pr.URL)
	}
	return b.String()
}

func checkRepo(repo string) error {
	if !entity.ValidGitHubRepo(repo) {
		return fmt.Errorf("%w: GitHub repository must look like owner/name, got %q", entity.ErrInvalid, repo)
	}
	return nil
}

var errTooLarge = errors.New("gh output too large")

// run executes gh and returns its output, at most limit bytes. Past the
// limit it returns what it has with errTooLarge.
func (c CLI) run(ctx context.Context, limit int, args ...string) ([]byte, error) {
	return c.runInput(ctx, limit, "", args...)
}

// runInput runs gh with stdin as its standard input, as the account on ctx
// (ports.WithGitHubAccount) when there is one.
func (c CLI) runInput(ctx context.Context, limit int, stdin string, args ...string) ([]byte, error) {
	var env []string
	if login := ports.GitHubAccountOf(ctx); login != "" {
		token, err := c.Token(ctx, login)
		if err != nil {
			return nil, err
		}
		env = append(env, "GH_TOKEN="+token)
	}
	return c.exec(ctx, limit, stdin, env, args...)
}

// Accounts lists the accounts signed in to gh for github.com, the active one
// first.
func (c CLI) Accounts(ctx context.Context) ([]entity.GitHubAccount, error) {
	out, err := c.exec(ctx, maxJSONBytes, "", withoutTokens(), "auth", "status", "--hostname", "github.com", "--json", "hosts")
	if err != nil {
		// An older gh without --json: only the active account is known.
		account, accountErr := c.Account(ctx)
		if accountErr != nil {
			return nil, err
		}
		account.Active = true
		return []entity.GitHubAccount{account}, nil
	}
	var status struct {
		Hosts map[string][]struct {
			Login  string
			Active bool
			State  string
		}
	}
	if err := json.Unmarshal(out, &status); err != nil {
		return nil, fmt.Errorf("read gh auth status: %w", err)
	}
	var accounts []entity.GitHubAccount
	for _, account := range status.Hosts["github.com"] {
		if account.Login != "" && account.State == "success" {
			accounts = append(accounts, entity.GitHubAccount{Login: account.Login, Active: account.Active})
		}
	}
	slices.SortStableFunc(accounts, func(a, b entity.GitHubAccount) int {
		switch {
		case a.Active == b.Active:
			return strings.Compare(a.Login, b.Login)
		case a.Active:
			return -1
		default:
			return 1
		}
	})
	if len(accounts) == 0 {
		return nil, fmt.Errorf("%w: gh is not signed in. Run gh auth login", entity.ErrGitHubUnavailable)
	}
	return accounts, nil
}

// Token returns gh's token for login on github.com without making it the
// active account.
func (c CLI) Token(ctx context.Context, login string) (string, error) {
	if !entity.ValidGitHubOwner(login) {
		return "", fmt.Errorf("%w: %q is not a GitHub login", entity.ErrInvalid, login)
	}
	out, err := c.exec(ctx, 4<<10, "", withoutTokens(), "auth", "token", "--hostname", "github.com", "--user", login)
	if err != nil {
		return "", fmt.Errorf("%w: gh has no token for %s; run gh auth login and sign in as %s (%v)",
			entity.ErrGitHubUnavailable, login, login, err)
	}
	token := strings.TrimSpace(string(out))
	if token == "" || strings.ContainsAny(token, " \n\r\t") {
		return "", fmt.Errorf("%w: gh returned no token for %s", entity.ErrGitHubUnavailable, login)
	}
	return token, nil
}

// withoutTokens clears token variables, so gh answers from its own sign-ins
// instead of a token in the app's environment.
func withoutTokens() []string { return []string{"GH_TOKEN=", "GITHUB_TOKEN="} }

// exec runs gh with stdin and env added to the app's environment.
func (c CLI) exec(ctx context.Context, limit int, stdin string, env []string, args ...string) ([]byte, error) {
	cmd := exec.CommandContext(ctx, c.binary, args...)
	cmd.Stdin = strings.NewReader(stdin)
	if cmd.Err != nil {
		return nil, fmt.Errorf("%w: the GitHub CLI (gh) is not installed. Install it from https://cli.github.com, then run gh auth login", entity.ErrGitHubUnavailable)
	}
	// Never prompt, page, or print update notices: nobody is at a terminal.
	cmd.Env = append(os.Environ(), "GH_PROMPT_DISABLED=1", "GH_NO_UPDATE_NOTIFIER=1", "GH_PAGER=cat", "NO_COLOR=1")
	cmd.Env = append(cmd.Env, env...)
	stdout := &capped{limit: limit}
	var stderr capped
	stderr.limit = 4 << 10
	cmd.Stdout, cmd.Stderr = stdout, &stderr
	cmd.WaitDelay = 2 * time.Second
	err := cmd.Run()
	if ctxErr := ctx.Err(); ctxErr != nil {
		return nil, ctxErr
	}
	if err != nil {
		detail := strings.TrimSpace(stderr.buf.String())
		lower := strings.ToLower(detail)
		if strings.Contains(lower, "gh auth login") || strings.Contains(lower, "not logged") || strings.Contains(lower, "authentication") {
			return nil, fmt.Errorf("%w: gh is not signed in. Run gh auth login", entity.ErrGitHubUnavailable)
		}
		if detail == "" {
			detail = err.Error()
		}
		return nil, fmt.Errorf("gh %s: %s", strings.Join(args[:min(2, len(args))], " "), detail)
	}
	if stdout.truncated {
		return stdout.buf.Bytes(), errTooLarge
	}
	return stdout.buf.Bytes(), nil
}

// capped keeps the first limit bytes written to it and drops the rest.
type capped struct {
	buf       bytes.Buffer
	limit     int
	truncated bool
}

func (c *capped) Write(data []byte) (int, error) {
	remaining := c.limit - c.buf.Len()
	if len(data) > remaining {
		c.truncated = true
	}
	c.buf.Write(data[:max(0, min(len(data), remaining))])
	return len(data), nil
}

// createdURL matches the issue or pull request URL gh prints.
var createdURL = regexp.MustCompile(`https://\S+/(?:issues|pull)/(\d+)`)

func parseCreated(out string) (entity.Created, error) {
	match := createdURL.FindStringSubmatch(out)
	if match == nil {
		return entity.Created{}, fmt.Errorf("gh did not print the new URL: %s", strings.TrimSpace(out))
	}
	number, _ := strconv.Atoi(match[1])
	return entity.Created{Number: number, URL: match[0]}, nil
}

// labelArgs adds one --label flag per label.
func labelArgs(args []string, labels []string) []string {
	for _, label := range labels {
		args = append(args, "--label", label)
	}
	return args
}

func (c CLI) CreateIssue(ctx context.Context, repo string, issue entity.NewIssue) (entity.Created, error) {
	if err := checkRepo(repo); err != nil {
		return entity.Created{}, err
	}
	// The body goes through stdin, so it never appears in a process listing.
	args := labelArgs([]string{"issue", "create", "--repo", repo, "--title", issue.Title, "--body-file", "-"}, issue.Labels)
	out, err := c.runInput(ctx, maxJSONBytes, issue.Body, args...)
	if err != nil {
		return entity.Created{}, writeError(err, repo)
	}
	return parseCreated(string(out))
}

func (c CLI) FindOpenIssue(ctx context.Context, repo, title string) (entity.Created, bool, error) {
	if err := checkRepo(repo); err != nil {
		return entity.Created{}, false, err
	}
	query := strings.ReplaceAll(title, `"`, " ")
	out, err := c.run(ctx, maxJSONBytes, "issue", "list", "--repo", repo, "--author", "@me", "--state", "open",
		"--search", `in:title "`+query+`"`, "--limit", "50", "--json", "number,title,url")
	if err != nil {
		return entity.Created{}, false, err
	}
	var issues []struct {
		Number int
		Title  string
		URL    string
	}
	if err := json.Unmarshal(out, &issues); err != nil {
		return entity.Created{}, false, fmt.Errorf("read gh issue list: %w", err)
	}
	for _, issue := range issues {
		if issue.Title == title {
			return entity.Created{Number: issue.Number, URL: issue.URL}, true, nil
		}
	}
	return entity.Created{}, false, nil
}

// FindOpenPullRequest implements ports.GitHub. It only reads.
func (c CLI) FindOpenPullRequest(ctx context.Context, repo, head, base string) (entity.Created, bool, error) {
	if err := checkRepo(repo); err != nil {
		return entity.Created{}, false, err
	}
	// gh matches --head by branch name; a fork's "owner:branch" is
	// compared by its branch.
	branch := head
	if i := strings.LastIndex(branch, ":"); i >= 0 {
		branch = branch[i+1:]
	}
	if strings.TrimSpace(branch) == "" {
		return entity.Created{}, false, fmt.Errorf("a pull request needs a head branch")
	}
	args := []string{"pr", "list", "--repo", repo, "--head", branch, "--state", "open", "--limit", "20",
		"--json", "number,url,headRefName,baseRefName"}
	if base != "" {
		args = append(args, "--base", base)
	}
	out, err := c.run(ctx, maxJSONBytes, args...)
	if err != nil {
		return entity.Created{}, false, err
	}
	var pulls []struct {
		Number      int
		URL         string
		HeadRefName string
		BaseRefName string
	}
	if err := json.Unmarshal(out, &pulls); err != nil {
		return entity.Created{}, false, fmt.Errorf("read gh pr list: %w", err)
	}
	for _, pull := range pulls {
		if pull.HeadRefName == branch && (base == "" || pull.BaseRefName == base) {
			return entity.Created{Number: pull.Number, URL: pull.URL}, true, nil
		}
	}
	return entity.Created{}, false, nil
}

func (c CLI) CreatePullRequest(ctx context.Context, repo string, pr entity.NewPullRequest) (entity.Created, error) {
	if err := checkRepo(repo); err != nil {
		return entity.Created{}, err
	}
	args := []string{"pr", "create", "--repo", repo, "--title", pr.Title, "--body-file", "-", "--head", pr.Head}
	if pr.Base != "" {
		args = append(args, "--base", pr.Base)
	}
	if pr.Draft {
		args = append(args, "--draft")
	}
	out, err := c.runInput(ctx, maxJSONBytes, pr.Body, labelArgs(args, pr.Labels)...)
	if err != nil {
		message := err.Error()
		// A retry finds the pull request the earlier attempt opened.
		if strings.Contains(message, "already exists") {
			if existing, parseErr := parseCreated(message); parseErr == nil {
				existing.Existing = true
				return existing, nil
			}
		}
		if strings.Contains(message, "No commits between") {
			return entity.Created{}, fmt.Errorf("branch %s has no commits that are not already in the base branch; push commits to it first", pr.Head)
		}
		if strings.Contains(message, "Head sha can't be blank") || strings.Contains(message, "Head ref must be a branch") {
			return entity.Created{}, fmt.Errorf("branch %s was not found in %s; push it first", pr.Head, repo)
		}
		return entity.Created{}, writeError(err, repo)
	}
	return parseCreated(string(out))
}

// writeError explains the common reasons GitHub refuses a write.
func writeError(err error, repo string) error {
	message := err.Error()
	switch {
	case strings.Contains(message, "Could not resolve to a Repository"):
		return fmt.Errorf("repository %s was not found, or the signed-in gh account cannot see it", repo)
	case strings.Contains(message, "not found") && strings.Contains(message, "label"):
		return fmt.Errorf("a label does not exist in %s; create it first or remove it from the step (%v)", repo, err)
	case strings.Contains(message, "has disabled issues") || strings.Contains(message, "issues are disabled"):
		return fmt.Errorf("issues are turned off in %s", repo)
	case strings.Contains(message, "must have push access") || strings.Contains(message, "Resource not accessible") || strings.Contains(message, "403"):
		return fmt.Errorf("the signed-in gh account may not write to %s (%v)", repo, err)
	}
	return err
}
