package services

import (
	"context"
	"errors"
	"slices"
	"strings"
	"sync"
	"sync/atomic"
	"testing"
	"time"

	"runfoundry/internal/domain/entity"
	"runfoundry/internal/domain/ports"
)

var agentActions = supervisedActions(entity.Step{ID: "a", Provider: "p", Prompt: "x"})

// sameBranchGitHub refuses to open a pull request until repaired is set,
// like gh when the head branch is the repository's default branch.
type sameBranchGitHub struct {
	*fakeGitHub
	repaired atomic.Bool
}

func (g *sameBranchGitHub) CreatePullRequest(ctx context.Context, repo string, pr entity.NewPullRequest) (entity.Created, error) {
	if !g.repaired.Load() {
		return entity.Created{}, errors.New(`gh pr create: head branch "ai/x" is the same as base branch "ai/x", cannot create a pull request`)
	}
	return g.fakeGitHub.CreatePullRequest(ctx, repo, pr)
}

// fixingClaude is the supervisor and the fix step: it asks for a fix, and
// its fix step repairs the repository.
type fixingClaude struct {
	mu         sync.Mutex
	github     *sameBranchGitHub
	decision   string
	supervisor []string
	fixes      []string
}

func (c *fixingClaude) Generate(_ context.Context, prompt string) (string, error) {
	c.mu.Lock()
	defer c.mu.Unlock()
	if strings.HasPrefix(prompt, "You supervise") {
		c.supervisor = append(c.supervisor, prompt)
		return c.decision, nil
	}
	c.fixes = append(c.fixes, prompt)
	c.github.repaired.Store(true)
	return "Created main and made it the default branch.\nSTEP_STATUS: DONE - main created", nil
}

func fixDefinition() entity.Definition {
	return entity.Definition{Version: 1, ID: "deliver", Steps: []entity.Step{
		{ID: "push-code", Provider: "bot", Prompt: "push"},
		{ID: "create-pr", Provider: "github", Action: entity.ActionCreatePullRequest, Head: "ai/x", Title: "feat"},
		{ID: "review", Provider: "bot", Prompt: "review {{ steps.create-pr.output }}"},
	}}
}

func TestSupervisorFixesAGitHubStepWithATemporaryStep(t *testing.T) {
	github := &sameBranchGitHub{fakeGitHub: &fakeGitHub{}}
	claude := &fixingClaude{github: github, decision: `{"action":"fix","fix":"If the repository has no main branch, create it from the first commit and make it the default branch.","reason":"The pushed branch is the repository's default branch, so the pull request has no base."}`}
	service := newGitHubRunService(t, github, map[string]ports.Provider{
		"bot":    providerFunc(func(context.Context, string) (string, error) { return "done", nil }),
		"claude": claude,
	})
	id, err := service.StartWith(fixDefinition(), entity.RunInput{Brief: "b", GitHubRepo: "me/app", Supervise: true})
	if err != nil {
		t.Fatal(err)
	}
	run := waitRun(t, service, id, finished)
	if run.State != entity.Succeeded {
		t.Fatalf("state %s\n%s", run.State, logsOf(run, 1))
	}
	ids := make([]string, len(run.Definition.Steps))
	for i, step := range run.Definition.Steps {
		ids[i] = step.ID
	}
	if !slices.Equal(ids, []string{"push-code", "fix-create-pr", "create-pr", "review"}) {
		t.Fatalf("steps %v", ids)
	}
	if needs := run.Definition.Prerequisites(2); !slices.Equal(needs, []string{"push-code", "fix-create-pr"}) {
		t.Fatalf("create-pr needs %v", needs)
	}
	// Every attempt still belongs to its step: create-pr failed once, then
	// opened the pull request after the fix step.
	var states []string
	for _, a := range run.Attempts {
		states = append(states, ids[a.Step]+":"+string(a.State))
	}
	if want := "push-code:succeeded create-pr:failed fix-create-pr:succeeded create-pr:succeeded review:succeeded"; strings.Join(states, " ") != want {
		t.Fatalf("attempts %s", strings.Join(states, " "))
	}
	if len(github.pulls) != 1 {
		t.Fatalf("%d pull requests", len(github.pulls))
	}
	if len(run.Fixes) != 1 || run.Fixes[0].For != "create-pr" || run.Fixes[0].Promoted {
		t.Fatalf("fixes %+v", run.Fixes)
	}
	if p := claude.supervisor[0]; !strings.Contains(p, "a GitHub step") || !strings.Contains(p, "is the same as base branch") ||
		!strings.Contains(p, "base: (empty: the repository's default branch)") || !strings.Contains(p, `"fix"`) {
		t.Fatalf("supervisor prompt lacks the step or the error:\n%s", p)
	}
	if len(claude.fixes) != 1 || !strings.Contains(claude.fixes[0], "create it from the first commit") {
		t.Fatalf("fix prompts %q", claude.fixes)
	}
	if logs := logsOf(run, 2); !strings.Contains(logs, `Added fix step "fix-create-pr"`) {
		t.Fatalf("fix not logged:\n%s", logs)
	}
}

func TestSupervisorMayNotRetryASignalStep(t *testing.T) {
	signal := supervisedActions(entity.Step{ID: "s", Provider: entity.ProviderSignal})
	if _, err := parseDecision(`{"action":"retry","reason":"r"}`, signal, false); err == nil {
		t.Fatal("a Signal step may be sent twice")
	}
	github := supervisedActions(entity.Step{ID: "g", Provider: entity.ProviderGitHub})
	d, err := parseDecision(`{"action":"retry","instruction":"ignored","reason":"gh was offline"}`, github, false)
	if err != nil || d.Instruction != "" {
		t.Fatalf("GitHub retry: %+v, %v", d, err)
	}
	if _, err := parseDecision(`{"action":"accept","reason":"r"}`, github, false); err == nil {
		t.Fatal("a failed GitHub step was accepted")
	}
	if _, err := parseDecision(`{"action":"fix","reason":"r"}`, github, false); err == nil {
		t.Fatal("fix without a task was accepted")
	}
	d, err = parseDecision(`{"action":"fix","fix":"git push --force origin main","reason":"r"}`, github, false)
	if err != nil || d.Action != entity.SuperviseAskHuman {
		t.Fatalf("bypassing fix gave %+v, %v", d, err)
	}
}

func TestFixStepIDAndPromptHaveNoPlaceholders(t *testing.T) {
	def := entity.Definition{Steps: []entity.Step{{ID: "fix-a"}, {ID: "fix-a-2"}}}
	if id := fixStepID(def, "a"); id != "fix-a-3" {
		t.Fatalf("id %q", id)
	}
	if id := fixStepID(entity.Definition{}, "group/child"); id != "fix-group-child" {
		t.Fatalf("id %q", id)
	}
	prompt := fixPrompt(entity.Step{ID: "a"}, "failed {{ steps.x.output }}", supervisorDecision{Fix: "echo {{x}}", Reason: "r"})
	if strings.Contains(prompt, "{{") || strings.Contains(prompt, "}}") {
		t.Fatalf("prompt keeps a placeholder:\n%s", prompt)
	}
}

func TestMergeFixesInsertsBeforeTheRepairedStep(t *testing.T) {
	workflow := fixDefinition()
	run := entity.Run{Definition: fixDefinition()}
	fix := entity.Step{ID: "fix-create-pr", Provider: "claude", Prompt: "make main", Needs: &[]string{"push-code"}}
	run.Definition.Steps = append(run.Definition.Steps, fix)
	run.Fixes = []entity.RunFix{
		{Step: "fix-create-pr", For: "create-pr"},
		{Step: "fix-inner", For: "group/child"},
		{Step: "fix-old", For: "review", Promoted: true},
	}
	merged, result := mergeFixes(workflow, run)
	ids := make([]string, len(merged.Steps))
	for i, step := range merged.Steps {
		ids[i] = step.ID
	}
	if !slices.Equal(ids, []string{"push-code", "fix-create-pr", "create-pr", "review"}) {
		t.Fatalf("steps %v", ids)
	}
	if needs := merged.Prerequisites(2); !slices.Equal(needs, []string{"push-code", "fix-create-pr"}) {
		t.Fatalf("create-pr needs %v", needs)
	}
	if needs := merged.Prerequisites(3); !slices.Equal(needs, []string{"create-pr"}) {
		t.Fatalf("review needs %v", needs)
	}
	if !slices.Equal(result.Promoted, []string{"fix-create-pr"}) || len(result.Skipped) != 1 || result.Skipped[0].Step != "fix-inner" {
		t.Fatalf("result %+v", result)
	}
	if len(workflow.Steps) != 3 || workflow.Steps[1].Needs != nil {
		t.Fatal("the workflow passed in was changed")
	}
	// Saving again adds nothing.
	again, result := mergeFixes(merged, run)
	if len(again.Steps) != 4 || !slices.Equal(result.Promoted, []string{"fix-create-pr"}) {
		t.Fatalf("second merge: %d steps, %+v", len(again.Steps), result)
	}
}

func TestFixWaitsForParallelStepsAndKeepsTheirAttempts(t *testing.T) {
	var fixed atomic.Bool
	agent := providerFunc(func(_ context.Context, prompt string) (string, error) {
		switch {
		case strings.HasPrefix(prompt, "You supervise"):
			return `{"action":"fix","fix":"Create the missing config file if it is not there.","reason":"config.yml is missing."}`, nil
		case strings.Contains(prompt, "repair step"):
			fixed.Store(true)
			return "STEP_STATUS: DONE - created config.yml", nil
		case prompt == "slow":
			time.Sleep(80 * time.Millisecond)
			return "slow done", nil
		case !fixed.Load():
			return "STEP_STATUS: FAILED - config.yml is missing", nil
		}
		return "built\nSTEP_STATUS: DONE - built", nil
	})
	service := newRetryService(t, map[string]ports.Provider{"p": agent, "claude": agent})
	def := entity.Definition{Version: 1, ID: "w", Steps: []entity.Step{
		{ID: "slow", Provider: "p", Prompt: "slow", Needs: needs()},
		{ID: "build", Provider: "p", Prompt: "build", Needs: needs()},
		{ID: "ship", Provider: "p", Prompt: "ship {{ steps.build.output }} {{ steps.slow.output }}", Needs: needs("slow", "build")},
	}}
	id, err := service.StartWith(def, entity.RunInput{Brief: "b", Supervise: true})
	if err != nil {
		t.Fatal(err)
	}
	run := waitRun(t, service, id, finished)
	if run.State != entity.Succeeded {
		t.Fatalf("state %s\n%s", run.State, logsOf(run, 2))
	}
	counts := map[string]int{}
	for _, a := range run.Attempts {
		counts[run.Definition.Steps[a.Step].ID+":"+string(a.State)]++
	}
	want := map[string]int{"slow:succeeded": 1, "build:failed": 1, "fix-build:succeeded": 1, "build:succeeded": 1, "ship:succeeded": 1}
	if len(counts) != len(want) {
		t.Fatalf("attempts %v", counts)
	}
	for k, n := range want {
		if counts[k] != n {
			t.Fatalf("attempts %v", counts)
		}
	}
}
