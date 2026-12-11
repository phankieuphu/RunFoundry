package services

import (
	"context"
	"fmt"
	"strings"
	"unicode/utf8"

	"ai-workflow-runner/internal/domain/entity"
	"ai-workflow-runner/internal/domain/ports"
)

const (
	// maxJiraSummaryRunes is Jira's limit for an issue summary.
	maxJiraSummaryRunes = 255
	// maxJiraTextRunes is Jira's limit for a description or comment.
	maxJiraTextRunes = 32767
	// defaultIssueType is the type of created issues whose step names none.
	defaultIssueType = "Task"
)

// WithJira lets workflows use Jira steps, through jira.
func WithJira(jira ports.Jira) RunOption {
	return func(s *RunService) { s.jira = jira }
}

// jiraCall is a Jira step with its templates filled in, ready to run.
type jiraCall struct {
	action  string
	project string
	issue   string
	create  entity.NewJiraIssue
	comment string
	// retried is true when the step ran before in this run, so a write may
	// already have happened.
	retried bool
}

// validateJira checks a step with provider "jira".
func (s *RunService) validateJira(step entity.Step) error {
	if s.jira == nil {
		return fmt.Errorf("step %q uses Jira, but Jira steps are not available", step.ID)
	}
	if step.Prompt != "" || step.ResponseStructure != "" {
		return fmt.Errorf("step %q runs a Jira action; remove its prompt and response_structure", step.ID)
	}
	if step.Repo != "" || step.Number != 0 || step.Head != "" || step.Base != "" || step.Draft || step.Reason != "" {
		return fmt.Errorf("step %q: repo, number, head, base, draft and reason are only for provider %q", step.ID, entity.ProviderGitHub)
	}
	if step.Project != "" && !entity.ValidJiraProject(step.Project) {
		return fmt.Errorf("step %q: project must be a Jira project key such as ABC, got %q", step.ID, step.Project)
	}
	if step.Issue != "" && !entity.ValidJiraIssue(step.Issue) {
		return fmt.Errorf("step %q: issue must be a Jira issue key such as ABC-123, got %q", step.ID, step.Issue)
	}
	for _, label := range step.Labels {
		if strings.TrimSpace(label) == "" || strings.ContainsAny(label, " \t\n") {
			return fmt.Errorf("step %q: Jira labels must be non-empty and contain no spaces", step.ID)
		}
	}
	unused := func(fields map[string]bool) error {
		for _, name := range []string{"project", "issue", "issue_type", "title", "body", "labels"} {
			if fields[name] {
				return fmt.Errorf("step %q: %s is not used by Jira action %s", step.ID, name, step.Action)
			}
		}
		return nil
	}
	switch step.Action {
	case entity.JiraReadIssue:
		return unused(map[string]bool{"project": step.Project != "", "issue_type": step.IssueType != "",
			"title": step.Title != "", "body": step.Body != "", "labels": len(step.Labels) > 0})
	case entity.JiraCreateIssue:
		if strings.TrimSpace(step.Title) == "" {
			return fmt.Errorf("step %q: create_issue needs a title (the issue summary)", step.ID)
		}
		return unused(map[string]bool{"issue": step.Issue != ""})
	case entity.JiraAddComment:
		if strings.TrimSpace(step.Body) == "" {
			return fmt.Errorf("step %q: add_comment needs a body (the comment)", step.ID)
		}
		return unused(map[string]bool{"project": step.Project != "", "issue_type": step.IssueType != "",
			"title": step.Title != "", "labels": len(step.Labels) > 0})
	case "":
		return fmt.Errorf("step %q: choose a Jira action: %s", step.ID, strings.Join(entity.JiraActions, ", "))
	default:
		return fmt.Errorf("step %q has unknown Jira action %q; use one of %s", step.ID, step.Action, strings.Join(entity.JiraActions, ", "))
	}
}

// jiraInputs checks that every Jira step has what it works on, from the step
// itself or from the run's input, and returns the issue keys the run needs to
// keep. project is the run's project key, already normalized.
func (s *RunService) jiraInputs(def entity.Definition, project string, given map[string]string) (map[string]string, error) {
	asks := make(map[string]bool)
	var kept map[string]string
	usesJira := false
	for _, step := range def.Steps {
		if !step.IsJira() {
			continue
		}
		usesJira = true
		if step.Action == entity.JiraCreateIssue && step.Project == "" && project == "" {
			return nil, fmt.Errorf("%w: step %q creates a Jira issue; choose a Jira project for the run", entity.ErrInvalid, step.ID)
		}
		if !step.AsksForJiraIssue() {
			continue
		}
		asks[step.ID] = true
		key := entity.NormalizeJiraKey(given[step.ID])
		if key == "" {
			return nil, fmt.Errorf("%w: enter the Jira issue key for step %q", entity.ErrInvalid, step.ID)
		}
		if !entity.ValidJiraIssue(key) {
			return nil, fmt.Errorf("%w: step %q: %q is not a Jira issue key such as ABC-123", entity.ErrInvalid, step.ID, given[step.ID])
		}
		if kept == nil {
			kept = make(map[string]string)
		}
		kept[step.ID] = key
	}
	for id := range given {
		if !asks[id] {
			return nil, fmt.Errorf("%w: %q is not a Jira step that asks for an issue key", entity.ErrInvalid, id)
		}
	}
	if usesJira {
		if err := s.jira.Configured(); err != nil {
			return nil, err
		}
	}
	return kept, nil
}

// prepareJira fills in the templates of a Jira step for one attempt.
func prepareJira(run entity.Run, step entity.Step, retried bool, outputs map[string]string) (jiraCall, error) {
	project, issue := run.JiraTarget(step)
	call := jiraCall{action: step.Action, project: project, issue: issue, retried: retried}
	if step.Action == entity.JiraReadIssue {
		return call, nil
	}
	body, err := renderPrompt(step.Body, run.Brief, outputs)
	if err != nil {
		return call, err
	}
	body = cutRunes(body, maxJiraTextRunes, "\n\n(Cut to fit Jira's 32,767 character limit.)")
	if step.Action == entity.JiraAddComment {
		if strings.TrimSpace(body) == "" {
			return call, fmt.Errorf("the comment is empty after filling in its placeholders")
		}
		call.comment = body
		return call, nil
	}
	title, err := renderPrompt(step.Title, run.Brief, outputs)
	if err != nil {
		return call, err
	}
	summary := oneLine(title)
	if summary == "" {
		return call, fmt.Errorf("the title is empty after filling in its placeholders")
	}
	summary = cutRunes(summary, maxJiraSummaryRunes, "…")
	issueType := strings.TrimSpace(step.IssueType)
	if issueType == "" {
		issueType = defaultIssueType
	}
	labels := make([]string, len(step.Labels))
	for i, label := range step.Labels {
		labels[i] = strings.TrimSpace(label)
	}
	call.create = entity.NewJiraIssue{Summary: summary, Description: body, Type: issueType, Labels: labels}
	return call, nil
}

// cutRunes shortens s to at most limit runes, ending it with note.
func cutRunes(s string, limit int, note string) string {
	if utf8.RuneCountInString(s) <= limit {
		return s
	}
	return string([]rune(s)[:limit-utf8.RuneCountInString(note)]) + note
}

// describe is the log line for the start of the call.
func (c jiraCall) describe() string {
	switch c.action {
	case entity.JiraReadIssue:
		return fmt.Sprintf("Reading Jira issue %s…", c.issue)
	case entity.JiraCreateIssue:
		return fmt.Sprintf("Creating %s %q in Jira project %s…", c.create.Type, c.create.Summary, c.project)
	default:
		return fmt.Sprintf("Commenting on Jira issue %s…", c.issue)
	}
}

// runJira runs the call and returns the step output for later prompts.
func (s *RunService) runJira(ctx context.Context, call jiraCall) (string, error) {
	switch call.action {
	case entity.JiraReadIssue:
		return s.jira.ReadIssue(ctx, call.issue)
	case entity.JiraCreateIssue:
		if call.retried {
			// The earlier attempt may have created the issue before failing.
			found, ok, err := s.jira.FindIssue(ctx, call.project, call.create.Summary)
			if err != nil {
				return "", fmt.Errorf("could not check for an issue created by the earlier attempt: %w", err)
			}
			if ok {
				found.Existing = true
				return jiraCreatedOutput("issue", call.project, call.create.Summary, call.create.Description, found), nil
			}
		}
		created, err := s.jira.CreateIssue(ctx, call.project, call.create)
		if err != nil {
			return "", err
		}
		return jiraCreatedOutput("issue", call.project, call.create.Summary, call.create.Description, created), nil
	default:
		if call.retried {
			found, ok, err := s.jira.FindComment(ctx, call.issue, call.comment)
			if err != nil {
				return "", fmt.Errorf("could not check for a comment added by the earlier attempt: %w", err)
			}
			if ok {
				found.Existing = true
				return jiraCreatedOutput("comment", call.issue, "", call.comment, found), nil
			}
		}
		created, err := s.jira.AddComment(ctx, call.issue, call.comment)
		if err != nil {
			return "", err
		}
		return jiraCreatedOutput("comment", call.issue, "", call.comment, created), nil
	}
}

// jiraCreatedOutput describes a created issue or comment in Markdown. where
// is the project of an issue or the issue of a comment.
func jiraCreatedOutput(kind, where, summary, text string, c entity.JiraCreated) string {
	var b strings.Builder
	place := "in project " + where
	if kind == "comment" {
		place = "on " + where
	}
	switch {
	case c.DryRun && kind == "comment":
		fmt.Fprintf(&b, "Demo mode: this comment was not added to Jira issue %s.\n\n", where)
	case c.DryRun:
		fmt.Fprintf(&b, "Demo mode: this Jira issue was not created in project %s.\n\n", where)
	case c.Existing:
		fmt.Fprintf(&b, "Found the Jira %s %s that an earlier attempt of this step created, so it was not created again: %s\n\n", kind, place, c.URL)
	case kind == "issue":
		fmt.Fprintf(&b, "Created Jira issue %s in %s: %s\n\n", c.Key, where, c.URL)
	default:
		fmt.Fprintf(&b, "Commented on Jira issue %s: %s\n\n", where, c.URL)
	}
	if summary != "" {
		fmt.Fprintf(&b, "**Summary:** %s\n\n", summary)
	}
	if !c.Existing && text != "" {
		b.WriteString(text + "\n")
	}
	return b.String()
}
