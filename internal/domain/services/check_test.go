package services

import (
	"context"
	"strings"
	"sync"
	"testing"

	"runfoundry/internal/domain/entity"
	"runfoundry/internal/domain/ports"
)

// scriptedCommands returns the exit codes in order, then the last one again.
type scriptedCommands struct {
	mu    sync.Mutex
	codes []int
	calls []string
	env   []map[string]string
}

func (c *scriptedCommands) Run(ctx context.Context, dir, command string) (int, string, error) {
	c.mu.Lock()
	defer c.mu.Unlock()
	c.calls = append(c.calls, command)
	c.env = append(c.env, ports.EnvOf(ctx))
	code := c.codes[min(len(c.calls), len(c.codes))-1]
	if code == 0 {
		return 0, "ok: 12 tests passed", nil
	}
	return code, "FAIL TestLogin: expected 200, got 500", nil
}

func (c *scriptedCommands) count() int {
	c.mu.Lock()
	defer c.mu.Unlock()
	return len(c.calls)
}

func newCheckService(t *testing.T, provider ports.Provider, codes ...int) (*RunService, *scriptedCommands) {
	t.Helper()
	service := newRetryService(t, map[string]ports.Provider{"p": provider})
	commands := &scriptedCommands{codes: codes}
	service.commands = commands
	return service, commands
}

func checkDefinition(retries int) entity.Definition {
	return entity.Definition{Version: 1, ID: "w", Steps: []entity.Step{
		{ID: "build", Provider: "p", Prompt: "build it"},
		{ID: "retry", Provider: "p", Prompt: "fix what failed", Check: "make test", Retries: &retries},
	}}
}

func TestPassingCheckSkipsTheAgent(t *testing.T) {
	var mu sync.Mutex
	var prompts []string
	service, commands := newCheckService(t, providerFunc(func(_ context.Context, prompt string) (string, error) {
		mu.Lock()
		defer mu.Unlock()
		prompts = append(prompts, prompt)
		return "done", nil
	}), 0)
	id, err := service.Start(checkDefinition(0), "brief", t.TempDir())
	if err != nil {
		t.Fatal(err)
	}
	run := waitRun(t, service, id, finished)
	if run.State != entity.Succeeded {
		t.Fatalf("state %s", run.State)
	}
	mu.Lock()
	defer mu.Unlock()
	if len(prompts) != 1 || prompts[0] != "build it" {
		t.Fatalf("the agent was called for the retry step: %q", prompts)
	}
	if commands.count() != 1 {
		t.Fatalf("check ran %d times, want 1", commands.count())
	}
	if out := run.Outputs()["retry"]; !strings.HasPrefix(out, "RETRY_STATUS: NOT_NEEDED") || !strings.Contains(out, "12 tests passed") {
		t.Fatalf("retry output %q", out)
	}
}

func TestFailingCheckGoesIntoThePromptAndIsCheckedAgain(t *testing.T) {
	var mu sync.Mutex
	var prompts []string
	service, commands := newCheckService(t, providerFunc(func(_ context.Context, prompt string) (string, error) {
		mu.Lock()
		defer mu.Unlock()
		prompts = append(prompts, prompt)
		return "RETRY_STATUS: SUCCEEDED", nil
	}), 2, 0)
	id, err := service.Start(checkDefinition(0), "brief", t.TempDir())
	if err != nil {
		t.Fatal(err)
	}
	run := waitRun(t, service, id, finished)
	if run.State != entity.Succeeded {
		t.Fatalf("state %s", run.State)
	}
	mu.Lock()
	defer mu.Unlock()
	if len(prompts) != 2 || !strings.Contains(prompts[1], "The check `make test` fails now") ||
		!strings.Contains(prompts[1], "expected 200, got 500") || !strings.Contains(prompts[1], "Exit code 2") {
		t.Fatalf("retry prompt lacks the check output: %q", prompts)
	}
	if commands.count() != 2 {
		t.Fatalf("check ran %d times, want 2 (before and after the agent)", commands.count())
	}
}

func TestCheckStillFailingFailsTheStepAndRetries(t *testing.T) {
	calls := 0
	var mu sync.Mutex
	service, commands := newCheckService(t, providerFunc(func(_ context.Context, prompt string) (string, error) {
		mu.Lock()
		defer mu.Unlock()
		calls++
		return "RETRY_STATUS: SUCCEEDED", nil
	}), 1, 1, 1, 0)
	id, err := service.Start(checkDefinition(1), "brief", t.TempDir())
	if err != nil {
		t.Fatal(err)
	}
	run := waitRun(t, service, id, finished)
	if run.State != entity.Succeeded {
		t.Fatalf("state %s", run.State)
	}
	var retryAttempts []entity.Attempt
	for _, attempt := range run.Attempts {
		if attempt.Step == 1 {
			retryAttempts = append(retryAttempts, attempt)
		}
	}
	if len(retryAttempts) != 2 || retryAttempts[0].State != entity.Failed ||
		!strings.Contains(retryAttempts[0].Error, "still fails after the agent") {
		t.Fatalf("retry attempts %+v", retryAttempts)
	}
	// Without a CLI session the automatic retry starts the step over, so
	// the check runs before and after the agent both times.
	if commands.count() != 4 {
		t.Fatalf("check ran %d times, want 4", commands.count())
	}
	mu.Lock()
	defer mu.Unlock()
	if calls != 3 {
		t.Fatalf("agent called %d times, want 3", calls)
	}
}

func TestReviseSkipsTheCheckBeforeTheAgent(t *testing.T) {
	service, commands := newCheckService(t, providerFunc(func(_ context.Context, prompt string) (string, error) {
		return "answer", nil
	}), 1, 0)
	id, err := service.Start(checkDefinition(0), "brief", t.TempDir())
	if err != nil {
		t.Fatal(err)
	}
	waitRun(t, service, id, finished)
	before := commands.count()
	if err := service.Revise(id, "retry", "say it differently"); err != nil {
		t.Fatal(err)
	}
	run := waitRun(t, service, id, func(r entity.Run) bool { return finished(r) && len(r.Attempts) == 3 })
	if run.State != entity.Succeeded {
		t.Fatalf("state %s", run.State)
	}
	if got := commands.count() - before; got != 1 {
		t.Fatalf("revise ran the check %d times, want 1 (after the agent only)", got)
	}
}

func TestCheckIsOnlyForAgentSteps(t *testing.T) {
	service, _ := newCheckService(t, providerFunc(func(context.Context, string) (string, error) { return "", nil }), 0)
	def := entity.Definition{Version: 1, ID: "w", Steps: []entity.Step{
		{ID: "a", Provider: "p", Prompt: "x"},
		{ID: "b", Uses: "other", Check: "make test"},
	}}
	if err := service.Validate(def); err == nil || !strings.Contains(err.Error(), "check is only for agent steps") {
		t.Fatalf("Validate = %v", err)
	}
}
