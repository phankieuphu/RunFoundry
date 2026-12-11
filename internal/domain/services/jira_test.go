package services

import (
	"context"
	"errors"
	"fmt"
	"strings"
	"sync"
	"testing"

	"ai-workflow-runner/internal/domain/entity"
	"ai-workflow-runner/internal/domain/ports"
)

var _ ports.Jira = (*fakeJira)(nil)

// fakeJira records reads and writes. lostReply makes that many writes
// happen and then fail, like a timeout after Jira received the request.
type fakeJira struct {
	mu          sync.Mutex
	unavailable bool
	reads       []string
	issues      []string // "PROJECT: summary"
	comments    []string // "KEY: body"
	writes      int
	lostReply   int
}

func (f *fakeJira) Configured() error {
	if f.unavailable {
		return fmt.Errorf("%w: Jira is not connected; set JIRA_URL", entity.ErrJiraUnavailable)
	}
	return nil
}

func (f *fakeJira) Account(context.Context) (entity.JiraAccount, error) {
	return entity.JiraAccount{Name: "Pat", ID: "me"}, nil
}

func (f *fakeJira) Projects(context.Context) ([]entity.JiraProject, error) { return nil, nil }

func (f *fakeJira) ReadIssue(_ context.Context, key string) (string, error) {
	f.mu.Lock()
	defer f.mu.Unlock()
	f.reads = append(f.reads, key)
	return "# " + key + ": Login fails", nil
}

func (f *fakeJira) lost() error {
	f.writes++
	if f.lostReply > 0 {
		f.lostReply--
		return errors.New("jira: timeout")
	}
	return nil
}

func (f *fakeJira) CreateIssue(_ context.Context, project string, issue entity.NewJiraIssue) (entity.JiraCreated, error) {
	f.mu.Lock()
	defer f.mu.Unlock()
	f.issues = append(f.issues, project+": "+issue.Summary+" ["+issue.Type+"]")
	key := fmt.Sprintf("%s-%d", project, len(f.issues))
	return entity.JiraCreated{Key: key, URL: "https://jira.test/browse/" + key}, f.lost()
}

func (f *fakeJira) FindIssue(_ context.Context, project, summary string) (entity.JiraCreated, bool, error) {
	f.mu.Lock()
	defer f.mu.Unlock()
	for i, issue := range f.issues {
		if strings.HasPrefix(issue, project+": "+summary+" [") {
			key := fmt.Sprintf("%s-%d", project, i+1)
			return entity.JiraCreated{Key: key, URL: "https://jira.test/browse/" + key}, true, nil
		}
	}
	return entity.JiraCreated{}, false, nil
}

func (f *fakeJira) AddComment(_ context.Context, key, body string) (entity.JiraCreated, error) {
	f.mu.Lock()
	defer f.mu.Unlock()
	f.comments = append(f.comments, key+": "+body)
	return entity.JiraCreated{Key: key, URL: "https://jira.test/browse/" + key + "?c"}, f.lost()
}

func (f *fakeJira) FindComment(_ context.Context, key, body string) (entity.JiraCreated, bool, error) {
	f.mu.Lock()
	defer f.mu.Unlock()
	for _, comment := range f.comments {
		if comment == key+": "+body {
			return entity.JiraCreated{Key: key, URL: "https://jira.test/browse/" + key + "?c"}, true, nil
		}
	}
	return entity.JiraCreated{}, false, nil
}

func newJiraRunService(t *testing.T, jira ports.Jira, workflows *catalog) ports.RunService {
	t.Helper()
	options := []RunOption{WithJira(jira), WithGitHub(&fakeGitHub{})}
	if workflows != nil {
		options = append(options, WithWorkflows(workflows.lookup))
	}
	service, err := NewRunService(NewRunner(map[string]ports.Provider{"bot": &echoBot{}}),
		&memoryRuns{runs: make(map[string]entity.Run)}, nil, options...)
	if err != nil {
		t.Fatal(err)
	}
	t.Cleanup(func() { service.Close() })
	return service
}

// triage reads an issue chosen at start, has an agent review it, files a
// follow-up in the run's project and comments on the issue.
func triage() entity.Definition {
	return entity.Definition{Version: 1, ID: "triage", Steps: []entity.Step{
		{ID: "read", Provider: "jira", Action: entity.JiraReadIssue},
		{ID: "review", Provider: "bot", Prompt: "review {{ steps.read.output }} for {{ input.brief }}"},
		{ID: "file", Provider: "jira", Action: entity.JiraCreateIssue, Title: "Follow up: {{ input.brief }}",
			Body: "{{ steps.review.output }}", Labels: []string{"ai"}},
		{ID: "reply", Provider: "jira", Action: entity.JiraAddComment, Body: "Filed: {{ steps.file.output }}"},
	}}
}

func TestJiraStepsReadCreateAndComment(t *testing.T) {
	jira := &fakeJira{}
	service := newJiraRunService(t, jira, nil)
	id, err := service.StartWith(triage(), entity.RunInput{Brief: "login", JiraProject: " ops ",
		JiraIssues: map[string]string{"read": "abc-1", "reply": "ABC-1"}})
	if err != nil {
		t.Fatal(err)
	}
	run := waitRun(t, service, id, func(run entity.Run) bool { return run.State == entity.Succeeded })
	if run.JiraProject != "OPS" || run.JiraIssues["read"] != "ABC-1" {
		t.Fatalf("run inputs = %q %v", run.JiraProject, run.JiraIssues)
	}
	if got := output(run, "review"); got != "[review # ABC-1: Login fails for login]" {
		t.Fatalf("review = %q", got)
	}
	if len(jira.issues) != 1 || jira.issues[0] != "OPS: Follow up: login [Task]" {
		t.Fatalf("issues = %q", jira.issues)
	}
	if got := output(run, "file"); !strings.Contains(got, "Created Jira issue OPS-1 in OPS: https://jira.test/browse/OPS-1") {
		t.Fatalf("file = %q", got)
	}
	if len(jira.comments) != 1 || !strings.HasPrefix(jira.comments[0], "ABC-1: Filed: Created Jira issue OPS-1") {
		t.Fatalf("comments = %q", jira.comments)
	}
}

func TestJiraRetryDoesNotWriteTwice(t *testing.T) {
	jira := &fakeJira{lostReply: 1}
	service := newJiraRunService(t, jira, nil)
	input := entity.RunInput{Brief: "login", JiraProject: "OPS", JiraIssues: map[string]string{"read": "ABC-1", "reply": "ABC-1"}}
	id, err := service.StartWith(triage(), input)
	if err != nil {
		t.Fatal(err)
	}
	waitRun(t, service, id, func(run entity.Run) bool { return run.State == entity.Failed })
	// The issue was created although the step failed; the retry finds it.
	jira.mu.Lock()
	jira.lostReply = 1 // the comment is lost the same way
	jira.mu.Unlock()
	if err := service.Retry(id); err != nil {
		t.Fatal(err)
	}
	waitRun(t, service, id, func(run entity.Run) bool { return run.State == entity.Failed })
	if err := service.Retry(id); err != nil {
		t.Fatal(err)
	}
	run := waitRun(t, service, id, func(run entity.Run) bool { return run.State == entity.Succeeded })
	if len(jira.issues) != 1 || len(jira.comments) != 1 {
		t.Fatalf("retries wrote again: issues %q, comments %q", jira.issues, jira.comments)
	}
	if got := output(run, "file"); !strings.Contains(got, "an earlier attempt of this step created") {
		t.Fatalf("file = %q", got)
	}
	if got := output(run, "reply"); !strings.Contains(got, "Found the Jira comment on ABC-1 that") {
		t.Fatalf("reply = %q", got)
	}
}

func TestJiraInputsAndValidation(t *testing.T) {
	service := newJiraRunService(t, &fakeJira{}, nil)
	issues := map[string]string{"read": "ABC-1", "reply": "ABC-1"}
	starts := []struct {
		name  string
		input entity.RunInput
		want  string
	}{
		{"no project", entity.RunInput{Brief: "b", JiraIssues: issues}, `step "file" creates a Jira issue; choose a Jira project`},
		{"no issue", entity.RunInput{Brief: "b", JiraProject: "OPS", JiraIssues: map[string]string{"read": "ABC-1"}}, `enter the Jira issue key for step "reply"`},
		{"bad issue", entity.RunInput{Brief: "b", JiraProject: "OPS", JiraIssues: map[string]string{"read": "ABC-1", "reply": "ABC"}}, "not a Jira issue key"},
		{"bad project", entity.RunInput{Brief: "b", JiraProject: "1x", JiraIssues: issues}, "Jira project must be a project key"},
		{"unknown step", entity.RunInput{Brief: "b", JiraProject: "OPS", JiraIssues: map[string]string{"read": "ABC-1", "reply": "ABC-1", "review": "ABC-2"}}, `"review" is not a Jira step`},
	}
	for _, test := range starts {
		t.Run(test.name, func(t *testing.T) {
			_, err := service.StartWith(triage(), test.input)
			if !errors.Is(err, entity.ErrInvalid) || !strings.Contains(err.Error(), test.want) {
				t.Fatalf("StartWith = %v, want %q", err, test.want)
			}
		})
	}
	off := newJiraRunService(t, &fakeJira{unavailable: true}, nil)
	if _, err := off.StartWith(triage(), entity.RunInput{Brief: "b", JiraProject: "OPS", JiraIssues: issues}); !errors.Is(err, entity.ErrJiraUnavailable) {
		t.Fatalf("unconfigured Jira = %v", err)
	}

	one := func(step entity.Step) entity.Definition {
		return entity.Definition{Version: 1, ID: "w", Steps: []entity.Step{step}}
	}
	definitions := []struct {
		name string
		def  entity.Definition
		want string
	}{
		{"no action", one(entity.Step{ID: "j", Provider: "jira"}), "choose a Jira action"},
		{"bad action", one(entity.Step{ID: "j", Provider: "jira", Action: "delete_issue"}), "unknown Jira action"},
		{"create needs title", one(entity.Step{ID: "j", Provider: "jira", Action: entity.JiraCreateIssue}), "needs a title"},
		{"comment needs body", one(entity.Step{ID: "j", Provider: "jira", Action: entity.JiraAddComment}), "needs a body"},
		{"read with title", one(entity.Step{ID: "j", Provider: "jira", Action: entity.JiraReadIssue, Title: "x"}), "title is not used"},
		{"bad issue key", one(entity.Step{ID: "j", Provider: "jira", Action: entity.JiraReadIssue, Issue: "abc-1"}), "ABC-123"},
		{"github field", one(entity.Step{ID: "j", Provider: "jira", Action: entity.JiraReadIssue, Repo: "a/b"}), "only for provider \"github\""},
		{"jira field on agent", one(entity.Step{ID: "j", Provider: "bot", Prompt: "p", Project: "OPS"}), "only for provider \"jira\""},
		{"jira field on github", one(entity.Step{ID: "j", Provider: "github", Action: entity.ActionReadPullRequest, Issue: "ABC-1"}), "only for provider \"jira\""},
		{"label with space", one(entity.Step{ID: "j", Provider: "jira", Action: entity.JiraCreateIssue, Title: "t", Labels: []string{"a b"}}), "no spaces"},
		{"prompt", one(entity.Step{ID: "j", Provider: "jira", Action: entity.JiraReadIssue, Prompt: "p"}), "remove its prompt"},
	}
	for _, test := range definitions {
		t.Run(test.name, func(t *testing.T) {
			if err := service.Validate(test.def); err == nil || !strings.Contains(err.Error(), test.want) {
				t.Fatalf("Validate = %v, want %q", err, test.want)
			}
		})
	}
}

// A workflow run by a Run workflow step uses the parent run's Jira project,
// and asks for its issue keys under the child step IDs.
func TestJiraInRunWorkflowStep(t *testing.T) {
	child := entity.Definition{Version: 1, ID: "file-bug", Steps: []entity.Step{
		{ID: "read", Provider: "jira", Action: entity.JiraReadIssue},
		{ID: "file", Provider: "jira", Action: entity.JiraCreateIssue, IssueType: "Bug", Title: "Bug from {{ steps.read.output }}"},
	}}
	parent := entity.Definition{Version: 1, ID: "parent", Steps: []entity.Step{
		{ID: "a", Uses: "file-bug", Needs: needs()},
		{ID: "b", Uses: "file-bug", Needs: needs()},
	}}
	jira := &fakeJira{}
	service := newJiraRunService(t, jira, &catalog{defs: map[string]entity.Definition{"file-bug": child}})
	id, err := service.StartWith(parent, entity.RunInput{Brief: "b", JiraProject: "OPS",
		JiraIssues: map[string]string{"a/read": "ABC-1", "b/read": "ABC-2"}})
	if err != nil {
		t.Fatal(err)
	}
	waitRun(t, service, id, func(run entity.Run) bool { return run.State == entity.Succeeded })
	jira.mu.Lock()
	defer jira.mu.Unlock()
	got := strings.Join(jira.issues, " | ")
	if !strings.Contains(got, "OPS: Bug from # ABC-1: Login fails [Bug]") || !strings.Contains(got, "OPS: Bug from # ABC-2: Login fails [Bug]") {
		t.Fatalf("issues = %s", got)
	}
}
