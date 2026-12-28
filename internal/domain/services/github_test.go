package services

import (
	"context"
	"errors"
	"fmt"
	"os"
	"path/filepath"
	"strings"
	"sync"
	"testing"

	"runfoundry/internal/domain/entity"
	"runfoundry/internal/domain/ports"
)

var _ ports.GitHub = (*fakeGitHub)(nil)

// fakeGitHub records reads and writes, and fails them on demand.
type fakeGitHub struct {
	clones  []string
	mu      sync.Mutex
	reads   []string
	fail    int // fail this many reads first
	issues  []entity.NewIssue
	pulls   []entity.NewPullRequest
	creates int              // CreateIssue calls
	closed  []entity.Created // issues and pull requests closed, in order
	reasons []string         // CloseIssue reasons, in order
	// lostReply makes this many CreateIssue calls create the issue and then
	// fail, like a timeout after GitHub received the request.
	lostReply int
	// accounts records the gh account each call ran as ("" for the active one).
	accounts []string
	// lostPullReply makes this many CreatePullRequest calls open the pull
	// request and then fail, like a timeout after GitHub received it.
	lostPullReply int
	// findPullErr makes FindOpenPullRequest fail; finds counts its calls.
	findPullErr error
	finds       int
}

func (f *fakeGitHub) FindOpenPullRequest(_ context.Context, repo, head, base string) (entity.Created, bool, error) {
	f.mu.Lock()
	defer f.mu.Unlock()
	f.finds++
	if f.findPullErr != nil {
		return entity.Created{}, false, f.findPullErr
	}
	for i, pull := range f.pulls {
		if pull.Head == head && (base == "" || pull.Base == base) {
			return entity.Created{Number: 9 + i, URL: fmt.Sprintf("https://github.com/%s/pull/%d", repo, 9+i)}, true, nil
		}
	}
	return entity.Created{}, false, nil
}

func (f *fakeGitHub) Accounts(context.Context) ([]entity.GitHubAccount, error) {
	return []entity.GitHubAccount{{Login: "octo", Active: true}, {Login: "work-bot"}}, nil
}

func (f *fakeGitHub) Token(_ context.Context, login string) (string, error) {
	if login != "octo" && login != "work-bot" {
		return "", fmt.Errorf("%w: no token for %s", entity.ErrGitHubUnavailable, login)
	}
	return "token-of-" + login, nil
}

func (f *fakeGitHub) CreateIssue(ctx context.Context, repo string, issue entity.NewIssue) (entity.Created, error) {
	f.mu.Lock()
	defer f.mu.Unlock()
	f.accounts = append(f.accounts, ports.GitHubAccountOf(ctx))
	f.creates++
	f.issues = append(f.issues, issue)
	number := len(f.issues)
	if f.lostReply > 0 {
		f.lostReply--
		return entity.Created{}, errors.New("gh: timeout")
	}
	return entity.Created{Number: number, URL: fmt.Sprintf("https://github.com/%s/issues/%d", repo, number)}, nil
}

func (f *fakeGitHub) FindOpenIssue(_ context.Context, repo, title string) (entity.Created, bool, error) {
	f.mu.Lock()
	defer f.mu.Unlock()
	for i, issue := range f.issues {
		if issue.Title == title {
			return entity.Created{Number: i + 1, URL: fmt.Sprintf("https://github.com/%s/issues/%d", repo, i+1)}, true, nil
		}
	}
	return entity.Created{}, false, nil
}

func (f *fakeGitHub) CreatePullRequest(_ context.Context, repo string, pr entity.NewPullRequest) (entity.Created, error) {
	f.mu.Lock()
	defer f.mu.Unlock()
	f.pulls = append(f.pulls, pr)
	if f.lostPullReply > 0 {
		f.lostPullReply--
		return entity.Created{}, errors.New("gh: Post https://api.github.com/graphql: net/http: request canceled (Client.Timeout exceeded)")
	}
	number := 8 + len(f.pulls)
	return entity.Created{Number: number, URL: fmt.Sprintf("https://github.com/%s/pull/%d", repo, number)}, nil
}

func (f *fakeGitHub) CloseIssue(_ context.Context, repo string, issue entity.Created, reason string) (entity.Created, error) {
	f.mu.Lock()
	defer f.mu.Unlock()
	f.reasons = append(f.reasons, reason)
	if issue.URL == "" {
		issue.URL = fmt.Sprintf("https://github.com/%s/issues/%d", repo, issue.Number)
	}
	f.closed = append(f.closed, issue)
	return issue, nil
}

func (f *fakeGitHub) ClosePullRequest(_ context.Context, repo string, pr entity.Created) (entity.Created, error) {
	f.mu.Lock()
	defer f.mu.Unlock()
	if pr.URL == "" {
		pr.URL = fmt.Sprintf("https://github.com/%s/pull/%d", repo, pr.Number)
	}
	f.closed = append(f.closed, pr)
	return pr, nil
}

func (f *fakeGitHub) Account(context.Context) (entity.GitHubAccount, error) {
	return entity.GitHubAccount{Login: "me"}, nil
}
func (f *fakeGitHub) Owners(context.Context) ([]string, error) { return []string{"me"}, nil }
func (f *fakeGitHub) Repositories(context.Context, string) ([]entity.Repository, error) {
	return nil, nil
}
func (f *fakeGitHub) PullRequests(context.Context, string) ([]entity.PullRequestSummary, error) {
	return nil, nil
}

// Clone makes dir with a README, as a clone of an empty-ish repository would.
func (f *fakeGitHub) Clone(_ context.Context, repo, dir string) error {
	f.mu.Lock()
	f.clones = append(f.clones, repo+" "+dir)
	f.mu.Unlock()
	if err := os.MkdirAll(dir, 0o755); err != nil {
		return err
	}
	return os.WriteFile(filepath.Join(dir, "README.md"), []byte("# "+repo+"\n"), 0o644)
}

func (f *fakeGitHub) ReadPullRequest(_ context.Context, repo string, number int) (string, error) {
	f.mu.Lock()
	defer f.mu.Unlock()
	f.reads = append(f.reads, fmt.Sprintf("%s#%d", repo, number))
	if f.fail > 0 {
		f.fail--
		return "", errors.New("gh: network down")
	}
	return fmt.Sprintf("PR %s#%d: fix the bug", repo, number), nil
}

func (f *fakeGitHub) readList() []string {
	f.mu.Lock()
	defer f.mu.Unlock()
	return append([]string(nil), f.reads...)
}

func newGitHubRunService(t *testing.T, github ports.GitHub, providers map[string]ports.Provider) ports.RunService {
	t.Helper()
	var options []RunOption
	if github != nil {
		options = append(options, WithGitHub(github))
	}
	service, err := NewRunService(NewRunner(providers), &memoryRuns{runs: make(map[string]entity.Run)}, nil, options...)
	if err != nil {
		t.Fatal(err)
	}
	t.Cleanup(func() { service.Close() })
	return service
}

func reviewDefinition() entity.Definition {
	return entity.Definition{Version: 1, ID: "review", Steps: []entity.Step{
		{ID: "pr", Provider: "github", Action: entity.ActionReadPullRequest},
		{ID: "review", Provider: "bot", Prompt: "Review this:\n{{ steps.pr.output }}"},
	}}
}

func TestGitHubStepValidation(t *testing.T) {
	bot := map[string]ports.Provider{"bot": providerFunc(func(context.Context, string) (string, error) { return "ok", nil })}
	step := func(s entity.Step) entity.Definition {
		return entity.Definition{Version: 1, ID: "w", Steps: []entity.Step{s}}
	}
	with := newGitHubRunService(t, &fakeGitHub{}, bot)
	without := newGitHubRunService(t, nil, bot)
	tests := []struct {
		name    string
		service ports.RunService
		def     entity.Definition
		want    string
	}{
		{"valid", with, step(entity.Step{ID: "pr", Provider: "github", Action: entity.ActionReadPullRequest, Repo: "a/b", Number: 3}), ""},
		{"needs GitHub", without, step(entity.Step{ID: "pr", Provider: "github", Action: entity.ActionReadPullRequest}), "not available"},
		{"no prompt", with, step(entity.Step{ID: "pr", Provider: "github", Action: entity.ActionReadPullRequest, Prompt: "x"}), "remove its prompt"},
		{"bad repo", with, step(entity.Step{ID: "pr", Provider: "github", Action: entity.ActionReadPullRequest, Repo: "-x"}), "owner/name"},
		{"bad number", with, step(entity.Step{ID: "pr", Provider: "github", Action: entity.ActionReadPullRequest, Number: -1}), "pull request number"},
		{"no action", with, step(entity.Step{ID: "pr", Provider: "github"}), "choose a GitHub action"},
		{"unknown action", with, step(entity.Step{ID: "pr", Provider: "github", Action: "merge"}), "unknown GitHub action"},
		{"read with title", with, step(entity.Step{ID: "pr", Provider: "github", Action: entity.ActionReadPullRequest, Title: "t"}), "title is not used"},
		{"issue", with, step(entity.Step{ID: "i", Provider: "github", Action: entity.ActionCreateIssue, Title: "{{ input.brief }}", Labels: []string{"bug"}}), ""},
		{"issue without title", with, step(entity.Step{ID: "i", Provider: "github", Action: entity.ActionCreateIssue, Body: "b"}), "needs a title"},
		{"issue with head", with, step(entity.Step{ID: "i", Provider: "github", Action: entity.ActionCreateIssue, Title: "t", Head: "x"}), "head is not used"},
		{"issue bad label", with, step(entity.Step{ID: "i", Provider: "github", Action: entity.ActionCreateIssue, Title: "t", Labels: []string{"a,b"}}), "no commas"},
		{"issue unknown step", with, step(entity.Step{ID: "i", Provider: "github", Action: entity.ActionCreateIssue, Title: "{{ steps.x.output }}"}), "invalid reference"},
		{"pull request", with, step(entity.Step{ID: "p", Provider: "github", Action: entity.ActionCreatePullRequest, Title: "t", Head: "feature", Draft: true}), ""},
		{"pull request without head", with, step(entity.Step{ID: "p", Provider: "github", Action: entity.ActionCreatePullRequest, Title: "t"}), "head branch"},
		{"close issue", with, step(entity.Step{ID: "c", Provider: "github", Action: entity.ActionCloseIssue, Number: 4, Reason: "not planned"}), ""},
		{"close issue without number", with, step(entity.Step{ID: "c", Provider: "github", Action: entity.ActionCloseIssue}), "needs the number"},
		{"close issue bad reason", with, step(entity.Step{ID: "c", Provider: "github", Action: entity.ActionCloseIssue, Number: 4, Reason: "duplicate"}), "reason must be"},
		{"close issue with title", with, step(entity.Step{ID: "c", Provider: "github", Action: entity.ActionCloseIssue, Number: 4, Title: "t"}), "title is not used"},
		{"close pull request", with, step(entity.Step{ID: "c", Provider: "github", Action: entity.ActionClosePullRequest, Number: 7}), ""},
		{"close pull request without number", with, step(entity.Step{ID: "c", Provider: "github", Action: entity.ActionClosePullRequest}), "needs the number"},
		{"close pull request with reason", with, step(entity.Step{ID: "c", Provider: "github", Action: entity.ActionClosePullRequest, Number: 7, Reason: "completed"}), "reason is not used"},
		{"create issue with reason", with, step(entity.Step{ID: "i", Provider: "github", Action: entity.ActionCreateIssue, Title: "t", Reason: "completed"}), "reason is not used"},
		{"agent with reason", with, step(entity.Step{ID: "a", Provider: "bot", Prompt: "p", Reason: "completed"}), "only for providers"},
		{"agent with action", with, step(entity.Step{ID: "a", Provider: "bot", Prompt: "p", Title: "x"}), "only for provider"},
	}
	for _, test := range tests {
		t.Run(test.name, func(t *testing.T) {
			err := test.service.Validate(test.def)
			if test.want == "" && err != nil || test.want != "" && (err == nil || !strings.Contains(err.Error(), test.want)) {
				t.Fatalf("Validate = %v, want %q", err, test.want)
			}
		})
	}
}

func TestGitHubStepNeedsRepositoryAndNumber(t *testing.T) {
	bot := map[string]ports.Provider{"bot": providerFunc(func(context.Context, string) (string, error) { return "ok", nil })}
	service := newGitHubRunService(t, &fakeGitHub{}, bot)
	tests := []struct {
		name  string
		input entity.RunInput
		want  string
	}{
		{"no repository", entity.RunInput{Brief: "b", PullRequests: map[string]int{"pr": 1}}, "choose a GitHub repository"},
		{"no number", entity.RunInput{Brief: "b", GitHubRepo: "me/app"}, "enter the pull request number"},
		{"bad repository", entity.RunInput{Brief: "b", GitHubRepo: "me", PullRequests: map[string]int{"pr": 1}}, "owner/name"},
		{"unknown step", entity.RunInput{Brief: "b", GitHubRepo: "me/app", PullRequests: map[string]int{"pr": 1, "review": 2}}, "not a GitHub step"},
	}
	for _, test := range tests {
		t.Run(test.name, func(t *testing.T) {
			_, err := service.StartWith(reviewDefinition(), test.input)
			if !errors.Is(err, entity.ErrInvalid) || !strings.Contains(err.Error(), test.want) {
				t.Fatalf("StartWith = %v, want ErrInvalid with %q", err, test.want)
			}
		})
	}
}

func TestGitHubStepFeedsLaterPromptAndRetryKeepsTarget(t *testing.T) {
	github := &fakeGitHub{fail: 1}
	var reviewed string
	service := newGitHubRunService(t, github, map[string]ports.Provider{
		"bot": providerFunc(func(_ context.Context, prompt string) (string, error) {
			reviewed = prompt
			return "looks good", nil
		}),
	})
	id, err := service.StartWith(reviewDefinition(), entity.RunInput{
		Brief: "review it", GitHubRepo: "me/app", PullRequests: map[string]int{"pr": 42},
	})
	if err != nil {
		t.Fatal(err)
	}
	failed := waitRun(t, service, id, func(run entity.Run) bool { return run.State == entity.Failed })
	if got := lastAttempt(failed).Error; got != "gh: network down" {
		t.Fatalf("failed attempt error = %q", got)
	}
	if failed.GitHubRepo != "me/app" || failed.PullRequests["pr"] != 42 {
		t.Fatalf("run did not keep its GitHub target: %q %v", failed.GitHubRepo, failed.PullRequests)
	}

	if err := service.Retry(id); err != nil {
		t.Fatal(err)
	}
	done := waitRun(t, service, id, func(run entity.Run) bool { return run.State == entity.Succeeded })
	if reads := github.readList(); strings.Join(reads, ",") != "me/app#42,me/app#42" {
		t.Fatalf("reads = %v, want the same pull request twice", reads)
	}
	if reviewed != "Review this:\nPR me/app#42: fix the bug" {
		t.Fatalf("review prompt = %q", reviewed)
	}
	var logs []string
	for _, entry := range done.Attempts[1].Logs {
		logs = append(logs, entry.Message)
	}
	if !strings.Contains(strings.Join(logs, "\n"), "Reading pull request #42 from me/app with gh") {
		t.Fatalf("logs = %q", logs)
	}
}

func TestGitHubStepOwnRepositoryAndNumber(t *testing.T) {
	github := &fakeGitHub{}
	service := newGitHubRunService(t, github, map[string]ports.Provider{
		"bot": providerFunc(func(context.Context, string) (string, error) { return "ok", nil }),
	})
	def := entity.Definition{Version: 1, ID: "w", Steps: []entity.Step{
		{ID: "pinned", Provider: "github", Action: entity.ActionReadPullRequest, Repo: "org/lib", Number: 7},
		{ID: "asked", Provider: "github", Action: entity.ActionReadPullRequest},
	}}
	// The pinned step needs nothing from the run; the other uses its input.
	id, err := service.StartWith(def, entity.RunInput{Brief: "b", GitHubRepo: "me/app", PullRequests: map[string]int{"asked": 5}})
	if err != nil {
		t.Fatal(err)
	}
	waitRun(t, service, id, func(run entity.Run) bool { return run.State == entity.Succeeded })
	if reads := github.readList(); strings.Join(reads, ",") != "org/lib#7,me/app#5" {
		t.Fatalf("reads = %v", reads)
	}
}

func TestCreateIssueUsesEarlierOutputsAndRetryDoesNotDuplicate(t *testing.T) {
	github := &fakeGitHub{lostReply: 1}
	service := newGitHubRunService(t, github, map[string]ports.Provider{
		"bot": providerFunc(func(context.Context, string) (string, error) { return "two bugs found", nil }),
	})
	def := entity.Definition{Version: 1, ID: "w", Steps: []entity.Step{
		{ID: "review", Provider: "bot", Prompt: "{{ input.brief }}"},
		{ID: "file", Provider: "github", Action: entity.ActionCreateIssue, Title: "Bugs in\n{{ input.brief }}",
			Body: "{{ steps.review.output }}", Labels: []string{" bug "}},
		{ID: "after", Provider: "bot", Prompt: "{{ steps.file.output }}"},
	}}
	id, err := service.StartWith(def, entity.RunInput{Brief: "login", GitHubRepo: "me/app"})
	if err != nil {
		t.Fatal(err)
	}
	failed := waitRun(t, service, id, func(run entity.Run) bool { return run.State == entity.Failed })
	if got := lastAttempt(failed).Error; got != "gh: timeout" {
		t.Fatalf("error = %q", got)
	}
	if err := service.Retry(id); err != nil {
		t.Fatal(err)
	}
	done := waitRun(t, service, id, func(run entity.Run) bool { return run.State == entity.Succeeded })
	if github.creates != 1 {
		t.Fatalf("CreateIssue called %d times, want 1", github.creates)
	}
	issue := github.issues[0]
	if issue.Title != "Bugs in login" || issue.Body != "two bugs found" || strings.Join(issue.Labels, ",") != "bug" {
		t.Fatalf("issue = %+v", issue)
	}
	var output string
	for _, attempt := range done.Attempts {
		if attempt.Step == 1 && attempt.State == entity.Succeeded {
			output = attempt.Output
		}
	}
	if !strings.Contains(output, "Found issue #1 in me/app") || !strings.Contains(output, "https://github.com/me/app/issues/1") {
		t.Fatalf("output = %q", output)
	}
}

func TestCreatePullRequestRendersBranches(t *testing.T) {
	github := &fakeGitHub{}
	service := newGitHubRunService(t, github, nil)
	def := entity.Definition{Version: 1, ID: "w", Steps: []entity.Step{
		{ID: "open", Provider: "github", Action: entity.ActionCreatePullRequest, Repo: "org/lib",
			Title: "Add {{ input.brief }}", Head: "feature/{{ input.brief }}", Base: "develop", Draft: true},
	}}
	id, err := service.StartWith(def, entity.RunInput{Brief: "search"})
	if err != nil {
		t.Fatal(err)
	}
	done := waitRun(t, service, id, func(run entity.Run) bool { return run.State == entity.Succeeded || run.State == entity.Failed })
	if done.State != entity.Succeeded {
		t.Fatalf("state = %s: %s", done.State, lastAttempt(done).Error)
	}
	want := entity.NewPullRequest{Title: "Add search", Head: "feature/search", Base: "develop", Draft: true, Labels: []string{}}
	if len(github.pulls) != 1 || fmt.Sprint(github.pulls[0]) != fmt.Sprint(want) {
		t.Fatalf("pulls = %+v", github.pulls)
	}
	if out := lastAttempt(done).Output; !strings.Contains(out, "Created pull request #9 in org/lib") || !strings.Contains(out, "feature/search → develop") {
		t.Fatalf("output = %q", out)
	}
}

func TestCreatePullRequestRejectsBadRenderedBranch(t *testing.T) {
	service := newGitHubRunService(t, &fakeGitHub{}, nil)
	def := entity.Definition{Version: 1, ID: "w", Steps: []entity.Step{
		{ID: "open", Provider: "github", Action: entity.ActionCreatePullRequest, Repo: "org/lib", Title: "t", Head: "{{ input.brief }}"},
	}}
	id, err := service.StartWith(def, entity.RunInput{Brief: "not a branch"})
	if err != nil {
		t.Fatal(err)
	}
	done := waitRun(t, service, id, func(run entity.Run) bool { return run.State == entity.Succeeded || run.State == entity.Failed })
	if done.State != entity.Failed || !strings.Contains(lastAttempt(done).Error, "not a branch name") {
		t.Fatalf("state = %s, error = %q", done.State, lastAttempt(done).Error)
	}
}

func TestCloseIssueAndPullRequest(t *testing.T) {
	github := &fakeGitHub{}
	service := newGitHubRunService(t, github, nil)
	def := entity.Definition{Version: 1, ID: "w", Steps: []entity.Step{
		{ID: "issue", Provider: "github", Action: entity.ActionCloseIssue, Number: 4, Reason: entity.CloseNotPlanned},
		{ID: "pr", Provider: "github", Action: entity.ActionClosePullRequest, Repo: "org/lib", Number: 7},
	}}
	id, err := service.StartWith(def, entity.RunInput{Brief: "tidy up", GitHubRepo: "me/app"})
	if err != nil {
		t.Fatal(err)
	}
	done := waitRun(t, service, id, func(run entity.Run) bool { return run.State == entity.Succeeded || run.State == entity.Failed })
	if done.State != entity.Succeeded {
		t.Fatalf("state = %s: %s", done.State, lastAttempt(done).Error)
	}
	if len(github.closed) != 2 || github.closed[0].Number != 4 || github.closed[1].Number != 7 {
		t.Fatalf("closed = %+v", github.closed)
	}
	if len(github.reasons) != 1 || github.reasons[0] != entity.CloseNotPlanned {
		t.Fatalf("reasons = %q", github.reasons)
	}
	outputs := done.Outputs()
	if got := outputs["issue"]; !strings.Contains(got, "Closed issue #4 in me/app: https://github.com/me/app/issues/4") {
		t.Fatalf("issue output = %q", got)
	}
	if got := outputs["pr"]; !strings.Contains(got, "Closed pull request #7 in org/lib: https://github.com/org/lib/pull/7") {
		t.Fatalf("pull request output = %q", got)
	}
}
