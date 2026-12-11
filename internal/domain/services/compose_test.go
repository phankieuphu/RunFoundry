package services

import (
	"context"
	"errors"
	"strings"
	"sync"
	"testing"

	"ai-workflow-runner/internal/domain/entity"
	"ai-workflow-runner/internal/domain/ports"
)

// childWorkflow drafts from its brief, then polishes the draft.
func childWorkflow(polish string) entity.Definition {
	return entity.Definition{Version: 1, ID: "child", Steps: []entity.Step{
		{ID: "draft", Provider: "bot", Prompt: "draft: {{ input.brief }}"},
		{ID: "polish", Provider: "bot", Prompt: polish + ": {{ steps.draft.output }}"},
	}}
}

// parentWorkflow plans, runs child twice side by side with different briefs,
// then joins both results.
func parentWorkflow() entity.Definition {
	return entity.Definition{Version: 1, ID: "parent", Steps: []entity.Step{
		{ID: "plan", Provider: "bot", Prompt: "plan: {{ input.brief }}"},
		{ID: "a", Uses: "child", With: map[string]string{"brief": "A {{ steps.plan.output }}"}, Needs: needs("plan")},
		{ID: "b", Uses: "child", Needs: needs("plan")},
		{ID: "join", Provider: "bot", Prompt: "join: {{ steps.a.output }} | {{ steps.b.output }}", Needs: needs("a", "b")},
	}}
}

// catalog is a mutable set of saved workflows.
type catalog struct {
	mu   sync.Mutex
	defs map[string]entity.Definition
}

func (c *catalog) lookup(id string) (entity.Definition, bool) {
	c.mu.Lock()
	defer c.mu.Unlock()
	def, ok := c.defs[id]
	return def, ok
}

func (c *catalog) set(def entity.Definition) {
	c.mu.Lock()
	defer c.mu.Unlock()
	c.defs[def.ID] = def
}

// echoBot answers each prompt with "[prompt]", records prompts and work
// folders, and fails prompts containing fail once.
type echoBot struct {
	mu      sync.Mutex
	prompts []string
	dirs    []string
	failed  bool
	fail    string
}

func (b *echoBot) Generate(ctx context.Context, prompt string) (string, error) {
	b.mu.Lock()
	defer b.mu.Unlock()
	b.prompts = append(b.prompts, prompt)
	b.dirs = append(b.dirs, ports.WorkDir(ctx))
	if b.fail != "" && strings.Contains(prompt, b.fail) && !b.failed {
		b.failed = true
		return "", errors.New("provider failed")
	}
	return "[" + prompt + "]", nil
}

func (b *echoBot) sawPrompt(prefix string) []string {
	b.mu.Lock()
	defer b.mu.Unlock()
	var seen []string
	for _, prompt := range b.prompts {
		if strings.HasPrefix(prompt, prefix) {
			seen = append(seen, prompt)
		}
	}
	return seen
}

func newComposeService(t *testing.T, workflows *catalog, bot ports.Provider) ports.RunService {
	t.Helper()
	service, err := NewRunService(NewRunner(map[string]ports.Provider{"bot": bot}),
		&memoryRuns{runs: make(map[string]entity.Run)}, nil, WithWorkflows(workflows.lookup))
	if err != nil {
		t.Fatal(err)
	}
	t.Cleanup(func() { service.Close() })
	return service
}

func output(run entity.Run, id string) string {
	return run.Outputs()[id]
}

func TestRunWorkflowTwiceInOneRunAndRetryUsesSnapshot(t *testing.T) {
	workflows := &catalog{defs: map[string]entity.Definition{"child": childWorkflow("polish")}}
	bot := &echoBot{fail: "join:"}
	service := newComposeService(t, workflows, bot)
	folder := t.TempDir()

	id, err := service.StartWith(parentWorkflow(), entity.RunInput{Brief: "topic", Workspace: folder})
	if err != nil {
		t.Fatal(err)
	}
	failed := waitRun(t, service, id, func(run entity.Run) bool { return run.State == entity.Failed })

	// Both invocations ran under the one run, each with its own steps.
	var ids, groups []string
	for _, step := range failed.Definition.Steps {
		ids = append(ids, step.ID)
		groups = append(groups, step.Group)
	}
	if got := strings.Join(ids, ","); got != "plan,a/draft,a/polish,a,b/draft,b/polish,b,join" {
		t.Fatalf("steps = %s", got)
	}
	if got := strings.Join(groups, ","); got != ",a,a,,b,b,," {
		t.Fatalf("groups = %q", got)
	}
	// a got its own brief; b inherited the parent's.
	if got := output(failed, "a/draft"); got != "[draft: A [plan: topic]]" {
		t.Fatalf("a/draft = %q", got)
	}
	if got := output(failed, "b/draft"); got != "[draft: topic]" {
		t.Fatalf("b/draft = %q", got)
	}
	want := "# child\n\n## draft\n\n[draft: topic]\n\n## polish\n\n[polish: [draft: topic]]\n"
	if got := output(failed, "b"); got != want {
		t.Fatalf("b = %q, want %q", got, want)
	}
	if output(failed, "a") == output(failed, "b") {
		t.Fatal("both invocations produced the same output")
	}
	// Every agent step, in and out of the child workflow, used the run's folder.
	for _, dir := range bot.dirs {
		if dir != folder {
			t.Fatalf("work dirs = %v, want %s", bot.dirs, folder)
		}
	}

	// Editing the child affects new runs only: the retry keeps the snapshot.
	workflows.set(childWorkflow("rewrite"))
	if err := service.Retry(id); err != nil {
		t.Fatal(err)
	}
	done := waitRun(t, service, id, func(run entity.Run) bool { return run.State == entity.Succeeded })
	if seen := bot.sawPrompt("rewrite"); len(seen) != 0 {
		t.Fatalf("retry used the edited child: %q", seen)
	}
	if got := output(done, "join"); !strings.Contains(got, "## polish") || !strings.HasPrefix(got, "[join: # child") {
		t.Fatalf("join = %q", got)
	}
	markdown, err := done.Markdown()
	if err != nil || strings.Contains(markdown, "## a/draft") || !strings.Contains(markdown, "\n## a\n") {
		t.Fatalf("markdown leaves out child steps: %v\n%s", err, markdown)
	}

	// A new run sees the edit.
	id, err = service.StartWith(parentWorkflow(), entity.RunInput{Brief: "again"})
	if err != nil {
		t.Fatal(err)
	}
	waitRun(t, service, id, func(run entity.Run) bool { return run.State == entity.Succeeded })
	if seen := bot.sawPrompt("rewrite"); len(seen) != 2 {
		t.Fatalf("new run prompts = %q", seen)
	}
}

func TestNestedWorkflowsStartAfterTheirStep(t *testing.T) {
	inner := entity.Definition{Version: 1, ID: "inner", Steps: []entity.Step{{ID: "x", Provider: "bot", Prompt: "x {{ input.brief }}"}}}
	middle := entity.Definition{Version: 1, ID: "middle", Steps: []entity.Step{
		{ID: "m", Provider: "bot", Prompt: "m {{ input.brief }}"},
		{ID: "in", Uses: "inner", With: map[string]string{"brief": "{{ steps.m.output }}"}},
	}}
	workflows := &catalog{defs: map[string]entity.Definition{"inner": inner, "middle": middle}}
	service := newComposeService(t, workflows, &echoBot{})
	def := entity.Definition{Version: 1, ID: "top", Steps: []entity.Step{
		{ID: "first", Provider: "bot", Prompt: "first"},
		{ID: "mid", Uses: "middle"},
	}}
	expanded, err := service.Expand(def)
	if err != nil {
		t.Fatal(err)
	}
	var lines []string
	for _, step := range expanded.Steps {
		lines = append(lines, step.ID+"<-"+strings.Join(*step.Needs, "+"))
	}
	want := "first<-,mid/m<-first,mid/in/x<-mid/m,mid/in<-mid/in/x,mid<-mid/m+mid/in"
	if got := strings.Join(lines, ","); got != want {
		t.Fatalf("expanded = %s\nwant       %s", got, want)
	}
	id, err := service.StartWith(def, entity.RunInput{Brief: "b"})
	if err != nil {
		t.Fatal(err)
	}
	run := waitRun(t, service, id, func(run entity.Run) bool { return run.State == entity.Succeeded })
	if got := output(run, "mid/in/x"); got != "[x [m b]]" {
		t.Fatalf("mid/in/x = %q", got)
	}
}

func TestRunWorkflowValidation(t *testing.T) {
	workflows := &catalog{defs: map[string]entity.Definition{
		"child": childWorkflow("polish"),
		"loopA": {Version: 1, ID: "loopA", Steps: []entity.Step{{ID: "toB", Uses: "loopB"}}},
		"loopB": {Version: 1, ID: "loopB", Steps: []entity.Step{{ID: "toA", Uses: "loopA"}}},
	}}
	service := newComposeService(t, workflows, &echoBot{})
	one := func(step entity.Step) entity.Definition {
		return entity.Definition{Version: 1, ID: "w", Steps: []entity.Step{{ID: "first", Provider: "bot", Prompt: "p"}, step}}
	}
	tests := []struct {
		name string
		def  entity.Definition
		want string
	}{
		{"valid", one(entity.Step{ID: "c", Uses: "child", With: map[string]string{"brief": "{{ steps.first.output }}"}}), ""},
		{"missing", one(entity.Step{ID: "c", Uses: "nope"}), `in w, step "c" runs workflow "nope", which does not exist`},
		{"loop", one(entity.Step{ID: "c", Uses: "loopA"}), "loop: w → loopA → loopB → loopA"},
		{"itself", entity.Definition{Version: 1, ID: "self", Steps: []entity.Step{{ID: "c", Uses: "self"}}}, "loop: self → self"},
		{"bad input", one(entity.Step{ID: "c", Uses: "child", With: map[string]string{"topic": "x"}}), "with only takes brief"},
		{"bad reference", one(entity.Step{ID: "c", Uses: "child", With: map[string]string{"brief": "{{ steps.later.output }}"}}), "invalid reference"},
		{"with prompt", one(entity.Step{ID: "c", Uses: "child", Prompt: "p"}), "remove its provider"},
	}
	for _, test := range tests {
		t.Run(test.name, func(t *testing.T) {
			err := service.Validate(test.def)
			if test.want == "" && err != nil || test.want != "" && (err == nil || !strings.Contains(err.Error(), test.want)) {
				t.Fatalf("Validate = %v, want %q", err, test.want)
			}
		})
	}
}

func TestCatalogProtectsWorkflowsInUse(t *testing.T) {
	runs := newComposeService(t, &catalog{defs: map[string]entity.Definition{}}, &echoBot{})
	parent := entity.Definition{Version: 1, ID: "parent", Steps: []entity.Step{{ID: "c", Uses: "child"}}}
	repo := &memoryWorkflows{stored: map[string]entity.Definition{"child": childWorkflow("polish"), "parent": parent}}
	service, err := NewWorkflowService(repo, runs.ValidateWith)
	if err != nil {
		t.Fatal(err)
	}
	if err := service.Delete("child"); !errors.Is(err, entity.ErrInvalid) || !strings.Contains(err.Error(), "parent runs this workflow") {
		t.Fatalf("Delete = %v", err)
	}
	loop := childWorkflow("polish")
	loop.Steps = append(loop.Steps, entity.Step{ID: "back", Uses: "parent"})
	if err := service.Update("child", loop); !errors.Is(err, entity.ErrInvalid) || !strings.Contains(err.Error(), "loop") {
		t.Fatalf("Update = %v", err)
	}
	if err := service.Delete("parent"); err != nil {
		t.Fatal(err)
	}
	if err := service.Delete("child"); err != nil {
		t.Fatal(err)
	}
}
