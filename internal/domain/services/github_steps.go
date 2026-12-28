package services

import (
	"context"
	"fmt"
	"regexp"
	"strings"
	"unicode/utf8"

	"runfoundry/internal/domain/entity"
)

const (
	// maxTitleRunes and maxBodyRunes are GitHub's limits for issue and pull
	// request titles and bodies.
	maxTitleRunes = 256
	maxBodyRunes  = 65536
)

// branchName accepts the branch names a rendered head or base may hold.
var branchName = regexp.MustCompile(`^[A-Za-z0-9._/-]{1,255}$`)

// githubCall is a GitHub step with its templates filled in, ready to run.
type githubCall struct {
	action string
	repo   string
	number int
	issue  entity.NewIssue
	pull   entity.NewPullRequest
	reason string // close_issue
	// retried is true when the step ran before in this run, so a write may
	// already have happened.
	retried bool
}

// validateGitHub checks a step with provider "github".
func (s *RunService) validateGitHub(step entity.Step) error {
	if s.github == nil {
		return fmt.Errorf("step %q uses GitHub, but GitHub steps are not available", step.ID)
	}
	if step.Prompt != "" || step.ResponseStructure != "" {
		return fmt.Errorf("step %q runs a GitHub action; remove its prompt and response_structure", step.ID)
	}
	if step.Project != "" || step.Issue != "" || step.IssueType != "" {
		return fmt.Errorf("step %q: project, issue and issue_type are only for provider %q", step.ID, entity.ProviderJira)
	}
	if step.Repo != "" && !entity.ValidGitHubRepo(step.Repo) {
		return fmt.Errorf("step %q: repo must look like owner/name, got %q", step.ID, step.Repo)
	}
	for _, label := range step.Labels {
		if strings.TrimSpace(label) == "" || strings.Contains(label, ",") {
			return fmt.Errorf("step %q: labels must be non-empty and contain no commas", step.ID)
		}
	}
	// notFor reports the first field the action does not use.
	notFor := func(fields map[string]bool) error {
		for _, name := range []string{"number", "title", "body", "labels", "head", "base", "draft", "reason"} {
			if fields[name] {
				return fmt.Errorf("step %q: %s is not used by action %s", step.ID, name, step.Action)
			}
		}
		return nil
	}
	if step.Reason != "" && step.Action != entity.ActionCloseIssue {
		return notFor(map[string]bool{"reason": true})
	}
	switch step.Action {
	case entity.ActionReadPullRequest:
		if step.Number < 0 {
			return fmt.Errorf("step %q: number must be a pull request number", step.ID)
		}
		return notFor(map[string]bool{"title": step.Title != "", "body": step.Body != "", "labels": len(step.Labels) > 0,
			"head": step.Head != "", "base": step.Base != "", "draft": step.Draft})
	case entity.ActionCreateIssue:
		if strings.TrimSpace(step.Title) == "" {
			return fmt.Errorf("step %q: create_issue needs a title", step.ID)
		}
		return notFor(map[string]bool{"number": step.Number != 0, "head": step.Head != "", "base": step.Base != "", "draft": step.Draft})
	case entity.ActionCreatePullRequest:
		if strings.TrimSpace(step.Title) == "" || strings.TrimSpace(step.Head) == "" {
			return fmt.Errorf("step %q: create_pull_request needs a title and a head branch", step.ID)
		}
		return notFor(map[string]bool{"number": step.Number != 0})
	case entity.ActionCloseIssue, entity.ActionClosePullRequest:
		// Closing is never asked at run start: the step names what it closes.
		if step.Number <= 0 {
			return fmt.Errorf("step %q: %s needs the number of what it closes", step.ID, step.Action)
		}
		if step.Reason != "" && step.Reason != entity.CloseCompleted && step.Reason != entity.CloseNotPlanned {
			return fmt.Errorf("step %q: reason must be %q or %q, got %q", step.ID, entity.CloseCompleted, entity.CloseNotPlanned, step.Reason)
		}
		return notFor(map[string]bool{"title": step.Title != "", "body": step.Body != "", "labels": len(step.Labels) > 0,
			"head": step.Head != "", "base": step.Base != "", "draft": step.Draft})
	case "":
		return fmt.Errorf("step %q: choose a GitHub action: %s", step.ID, strings.Join(entity.GitHubActions, ", "))
	default:
		return fmt.Errorf("step %q has unknown GitHub action %q; use one of %s", step.ID, step.Action, strings.Join(entity.GitHubActions, ", "))
	}
}

// prepareGitHub fills in the templates of a GitHub step for one attempt.
func prepareGitHub(run entity.Run, step entity.Step, retried bool, outputs map[string]string) (githubCall, error) {
	repo, number := run.GitHubTarget(step)
	call := githubCall{action: step.Action, repo: repo, number: number, retried: retried}
	switch step.Action {
	case entity.ActionReadPullRequest, entity.ActionClosePullRequest:
		return call, nil
	case entity.ActionCloseIssue:
		call.reason = step.Reason
		return call, nil
	}
	var fields [4]string
	for i, template := range []string{step.Title, step.Body, step.Head, step.Base} {
		value, err := renderPrompt(template, run.Brief, outputs)
		if err != nil {
			return call, err
		}
		fields[i] = value
	}
	title := oneLine(fields[0])
	if title == "" {
		return call, fmt.Errorf("the title is empty after filling in its placeholders")
	}
	if utf8.RuneCountInString(title) > maxTitleRunes {
		title = string([]rune(title)[:maxTitleRunes-1]) + "…"
	}
	body := fields[1]
	if utf8.RuneCountInString(body) > maxBodyRunes {
		const note = "\n\n_(Cut to fit GitHub's 65,536 character limit.)_"
		body = string([]rune(body)[:maxBodyRunes-utf8.RuneCountInString(note)]) + note
	}
	labels := make([]string, len(step.Labels))
	for i, label := range step.Labels {
		labels[i] = strings.TrimSpace(label)
	}
	if step.Action == entity.ActionCreateIssue {
		call.issue = entity.NewIssue{Title: title, Body: body, Labels: labels}
		return call, nil
	}
	head, base := strings.TrimSpace(fields[2]), strings.TrimSpace(fields[3])
	if !validBranch(head) {
		return call, fmt.Errorf("head %q is not a branch name", head)
	}
	if base != "" && !validBranch(base) {
		return call, fmt.Errorf("base %q is not a branch name", base)
	}
	call.pull = entity.NewPullRequest{Title: title, Body: body, Head: head, Base: base, Draft: step.Draft, Labels: labels}
	return call, nil
}

func validBranch(name string) bool {
	return branchName.MatchString(name) && !strings.Contains(name, "..") && !strings.HasPrefix(name, "-") &&
		!strings.HasPrefix(name, "/") && !strings.HasSuffix(name, "/") && !strings.HasSuffix(name, ".lock")
}

// oneLine joins the lines of s with spaces, for a title.
func oneLine(s string) string { return strings.Join(strings.Fields(s), " ") }

// describe is the log line for the start of the call.
func (c githubCall) describe() string {
	switch c.action {
	case entity.ActionReadPullRequest:
		return fmt.Sprintf("Reading pull request #%d from %s with gh…", c.number, c.repo)
	case entity.ActionCreateIssue:
		return fmt.Sprintf("Creating issue %q in %s with gh…", c.issue.Title, c.repo)
	case entity.ActionCloseIssue:
		reason := c.reason
		if reason == "" {
			reason = entity.CloseCompleted
		}
		return fmt.Sprintf("Closing issue #%d in %s as %s with gh…", c.number, c.repo, reason)
	case entity.ActionClosePullRequest:
		return fmt.Sprintf("Closing pull request #%d in %s without merging, with gh…", c.number, c.repo)
	default:
		base := c.pull.Base
		if base == "" {
			base = "the default branch"
		}
		return fmt.Sprintf("Creating pull request %q from %s into %s in %s with gh…", c.pull.Title, c.pull.Head, base, c.repo)
	}
}

// runGitHub runs the call and returns the step output for later prompts.
func (s *RunService) runGitHub(ctx context.Context, call githubCall) (string, error) {
	switch call.action {
	case entity.ActionReadPullRequest:
		return s.github.ReadPullRequest(ctx, call.repo, call.number)
	case entity.ActionCreateIssue:
		if call.retried {
			// The earlier attempt may have created the issue before failing.
			found, ok, err := s.github.FindOpenIssue(ctx, call.repo, call.issue.Title)
			if err != nil {
				return "", fmt.Errorf("could not check for an issue opened by the earlier attempt: %w", err)
			}
			if ok {
				found.Existing = true
				return createdOutput("issue", call.repo, call.issue.Title, call.issue.Body, "", found), nil
			}
		}
		created, err := s.github.CreateIssue(ctx, call.repo, call.issue)
		if err != nil {
			return "", err
		}
		return createdOutput("issue", call.repo, call.issue.Title, call.issue.Body, "", created), nil
	case entity.ActionCloseIssue:
		// Closing an issue that is already closed succeeds, so a retry is safe.
		closed, err := s.github.CloseIssue(ctx, call.repo, entity.Created{Number: call.number}, call.reason)
		if err != nil {
			return "", err
		}
		return closedOutput("issue", call.repo, closed), nil
	case entity.ActionClosePullRequest:
		closed, err := s.github.ClosePullRequest(ctx, call.repo, entity.Created{Number: call.number})
		if err != nil {
			return "", err
		}
		return closedOutput("pull request", call.repo, closed), nil
	default:
		base := call.pull.Base
		if base == "" {
			base = "the default branch"
		}
		branches := fmt.Sprintf("%s → %s", call.pull.Head, base)
		if call.retried {
			// The earlier attempt may have opened the pull request before
			// failing (a lost reply): verify against GitHub before any
			// write, reuse what it finds, and write nothing when the state
			// cannot be established.
			found, ok, err := s.github.FindOpenPullRequest(ctx, call.repo, call.pull.Head, call.pull.Base)
			if err != nil {
				return "", fmt.Errorf("could not verify whether an earlier attempt already opened a pull request from %s, so none was created: %w", call.pull.Head, err)
			}
			if ok {
				found.Existing = true
				return createdOutput("pull request", call.repo, call.pull.Title, call.pull.Body, branches, found), nil
			}
		}
		created, err := s.github.CreatePullRequest(ctx, call.repo, call.pull)
		if err != nil {
			return "", err
		}
		return createdOutput("pull request", call.repo, call.pull.Title, call.pull.Body, branches, created), nil
	}
}

// createdOutput describes a created issue or pull request in Markdown.
func createdOutput(kind, repo, title, body, branches string, c entity.Created) string {
	var b strings.Builder
	switch {
	case c.DryRun:
		fmt.Fprintf(&b, "Demo mode: this %s was not created in %s.\n\n", kind, repo)
	case c.Existing:
		reason := "opened by an earlier attempt of this step"
		if branches != "" {
			reason = "already open for this branch"
		}
		fmt.Fprintf(&b, "Found %s #%d in %s, %s, so it was not created again: %s\n\n", kind, c.Number, repo, reason, c.URL)
	default:
		fmt.Fprintf(&b, "Created %s #%d in %s: %s\n\n", kind, c.Number, repo, c.URL)
	}
	fmt.Fprintf(&b, "**Title:** %s\n", title)
	if branches != "" {
		fmt.Fprintf(&b, "**Branches:** %s\n", branches)
	}
	if !c.Existing && body != "" {
		b.WriteString("\n" + body + "\n")
	}
	return b.String()
}

// closedOutput describes a closed issue or pull request.
func closedOutput(kind, repo string, c entity.Created) string {
	if c.DryRun {
		return fmt.Sprintf("Demo mode: %s #%d in %s was not closed.\n", kind, c.Number, repo)
	}
	return fmt.Sprintf("Closed %s #%d in %s: %s\n", kind, c.Number, repo, c.URL)
}
