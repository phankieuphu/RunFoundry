package services

import (
	"context"
	"errors"
	"strings"
	"sync"
	"sync/atomic"
	"testing"
	"time"

	"ai-workflow-runner/internal/domain/entity"
	"ai-workflow-runner/internal/domain/ports"
)

func needs(ids ...string) *[]string { return &ids }

// parallelDefinition has two independent agents and a step combining them.
func parallelDefinition() entity.Definition {
	return entity.Definition{Version: 1, ID: "panel", Steps: []entity.Step{
		{ID: "agent-a", Provider: "a", Prompt: "A: {{ input.brief }}", Needs: needs()},
		{ID: "agent-b", Provider: "b", Prompt: "B: {{ input.brief }}", Needs: needs()},
		{ID: "combine", Provider: "c", Prompt: "{{ steps.agent-a.output }} + {{ steps.agent-b.output }}",
			Needs: needs("agent-a", "agent-b")},
	}}
}

func attemptsOf(run entity.Run, step int) []entity.Attempt {
	var attempts []entity.Attempt
	for _, attempt := range run.Attempts {
		if attempt.Step == step {
			attempts = append(attempts, attempt)
		}
	}
	return attempts
}

func waitSignal(t *testing.T, ch <-chan struct{}, what string) {
	t.Helper()
	select {
	case <-ch:
	case <-time.After(3 * time.Second):
		t.Fatalf("timed out waiting for %s", what)
	}
}

func TestParallelAgentsRunTogetherThenCombine(t *testing.T) {
	startedA, startedB := make(chan struct{}), make(chan struct{})
	release := make(chan struct{})
	var combinePrompt string
	agent := func(started chan struct{}, output string) ports.Provider {
		return streamFunc(func(ctx context.Context, _ string, onText func(string)) (string, error) {
			close(started)
			select {
			case <-release:
			case <-ctx.Done():
				return "", ctx.Err()
			}
			onText(output)
			return output, nil
		})
	}
	service := newTestRunService(t, map[string]ports.Provider{
		"a": agent(startedA, "answer A"),
		"b": agent(startedB, "answer B"),
		"c": streamFunc(func(_ context.Context, prompt string, _ func(string)) (string, error) {
			combinePrompt = prompt
			return "combined", nil
		}),
	})
	id, err := service.Start(parallelDefinition(), "question", "")
	if err != nil {
		t.Fatal(err)
	}
	// Neither agent can finish before release, so both starting proves they
	// run at the same time.
	waitSignal(t, startedA, "agent A to start")
	waitSignal(t, startedB, "agent B to start")
	running, err := service.Get(id)
	if err != nil {
		t.Fatal(err)
	}
	if len(running.Attempts) != 2 || running.Attempts[0].State != entity.Running || running.Attempts[1].State != entity.Running {
		t.Fatalf("expected two running attempts and the combine step waiting: %+v", running.Attempts)
	}
	close(release)

	done := waitRun(t, service, id, func(run entity.Run) bool { return run.State != entity.Running })
	if done.State != entity.Succeeded {
		t.Fatalf("run %s: %+v", done.State, done.Attempts)
	}
	a, b, c := attemptsOf(done, 0), attemptsOf(done, 1), attemptsOf(done, 2)
	if len(a) != 1 || a[0].Output != "answer A" || len(b) != 1 || b[0].Output != "answer B" {
		t.Fatalf("outputs landed under the wrong agent: A=%+v B=%+v", a, b)
	}
	if len(c) != 1 || c[0].StartedAt.Before(a[0].FinishedAt) || c[0].StartedAt.Before(b[0].FinishedAt) {
		t.Fatalf("combine started before both agents finished: %+v", c)
	}
	if combinePrompt != "answer A + answer B" {
		t.Fatalf("combine prompt = %q", combinePrompt)
	}
}

func TestParallelFailureBlocksDependentsAndRetryRunsOnlyUnfinishedWork(t *testing.T) {
	var callsA, callsB, callsC atomic.Int32
	service := newTestRunService(t, map[string]ports.Provider{
		"a": streamFunc(func(context.Context, string, func(string)) (string, error) {
			callsA.Add(1)
			// Finish after B fails, to show independent agents are not stopped.
			time.Sleep(50 * time.Millisecond)
			return "answer A", nil
		}),
		"b": streamFunc(func(context.Context, string, func(string)) (string, error) {
			if callsB.Add(1) == 1 {
				return "", errors.New("rate limited")
			}
			return "answer B", nil
		}),
		"c": streamFunc(func(context.Context, string, func(string)) (string, error) {
			callsC.Add(1)
			return "combined", nil
		}),
	})
	id, err := service.Start(parallelDefinition(), "question", "")
	if err != nil {
		t.Fatal(err)
	}
	failed := waitRun(t, service, id, func(run entity.Run) bool { return run.State != entity.Running })
	if failed.State != entity.Failed {
		t.Fatalf("run %s", failed.State)
	}
	if a := attemptsOf(failed, 0); len(a) != 1 || a[0].State != entity.Succeeded {
		t.Fatalf("agent A should finish despite B failing: %+v", a)
	}
	if blocked := failed.Blocked(); blocked[0] || blocked[1] || !blocked[2] {
		t.Fatalf("blocked = %v, want only the combine step", blocked)
	}
	if callsC.Load() != 0 {
		t.Fatal("combine ran although agent B failed")
	}

	if err := service.Retry(id); err != nil {
		t.Fatal(err)
	}
	done := waitRun(t, service, id, func(run entity.Run) bool { return run.State != entity.Running })
	if done.State != entity.Succeeded {
		t.Fatalf("retried run %s", done.State)
	}
	if callsA.Load() != 1 || callsB.Load() != 2 || callsC.Load() != 1 {
		t.Fatalf("retry should rerun only B and the combine step: a=%d b=%d c=%d", callsA.Load(), callsB.Load(), callsC.Load())
	}
	if len(done.Attempts) != 4 {
		t.Fatalf("attempts = %d, want 4", len(done.Attempts))
	}
}

func TestParallelContinueTargetsOneAgent(t *testing.T) {
	var mu sync.Mutex
	prompts := map[string][]string{}
	agent := func(name string) ports.Provider {
		return streamFunc(func(_ context.Context, prompt string, onText func(string)) (string, error) {
			mu.Lock()
			prompts[name] = append(prompts[name], prompt)
			calls := len(prompts[name])
			mu.Unlock()
			if calls == 1 {
				onText(name + " partial")
				return "", errors.New("connection reset")
			}
			onText(" rest")
			return " rest", nil
		})
	}
	service := newTestRunService(t, map[string]ports.Provider{
		"a": agent("a"), "b": agent("b"),
		"c": streamFunc(func(context.Context, string, func(string)) (string, error) { return "combined", nil }),
	})
	id, err := service.Start(parallelDefinition(), "question", "")
	if err != nil {
		t.Fatal(err)
	}
	failed := waitRun(t, service, id, func(run entity.Run) bool { return run.State != entity.Running })
	if partials := failed.ContinuablePartials(); partials[0] != "a partial" || partials[1] != "b partial" {
		t.Fatalf("partials = %v", partials)
	}
	if err := service.Continue(id, "combine"); !errors.Is(err, entity.ErrState) {
		t.Fatalf("continuing a step without partial output returned %v", err)
	}
	if err := service.Continue(id, "missing"); !errors.Is(err, entity.ErrInvalid) {
		t.Fatalf("continuing an unknown step returned %v", err)
	}

	if err := service.Continue(id, "agent-b"); err != nil {
		t.Fatal(err)
	}
	done := waitRun(t, service, id, func(run entity.Run) bool { return run.State != entity.Running })
	if done.State != entity.Succeeded {
		t.Fatalf("run %s", done.State)
	}
	b := attemptsOf(done, 1)
	if got := b[len(b)-1].Output; got != "b partial rest" {
		t.Fatalf("agent B continued output = %q", got)
	}
	mu.Lock()
	defer mu.Unlock()
	if !strings.Contains(prompts["b"][1], "b partial") {
		t.Fatalf("agent B was not asked to continue: %q", prompts["b"][1])
	}
	// Agent A was not selected, so it starts over.
	if prompts["a"][1] != "A: question" {
		t.Fatalf("agent A should start over, got %q", prompts["a"][1])
	}
}

func TestParallelCancelStopsEveryAgent(t *testing.T) {
	started := make(chan struct{}, 2)
	wait := streamFunc(func(ctx context.Context, _ string, onText func(string)) (string, error) {
		onText("thinking")
		started <- struct{}{}
		<-ctx.Done()
		return "", ctx.Err()
	})
	service := newTestRunService(t, map[string]ports.Provider{"a": wait, "b": wait, "c": wait})
	id, err := service.Start(parallelDefinition(), "question", "")
	if err != nil {
		t.Fatal(err)
	}
	waitSignal(t, started, "first agent")
	waitSignal(t, started, "second agent")
	if err := service.Cancel(id); err != nil {
		t.Fatal(err)
	}
	canceled := waitRun(t, service, id, func(run entity.Run) bool { return run.State != entity.Running })
	if canceled.State != entity.Canceled || len(canceled.Attempts) != 2 {
		t.Fatalf("run %s with %d attempts", canceled.State, len(canceled.Attempts))
	}
	for _, attempt := range canceled.Attempts {
		if attempt.State != entity.Canceled || attempt.Output != "thinking" {
			t.Fatalf("attempt not canceled with its partial output: %+v", attempt)
		}
	}
}

func TestParallelMaxParallelLimitsConcurrency(t *testing.T) {
	var active, peak atomic.Int32
	slow := streamFunc(func(context.Context, string, func(string)) (string, error) {
		n := active.Add(1)
		for {
			old := peak.Load()
			if n <= old || peak.CompareAndSwap(old, n) {
				break
			}
		}
		time.Sleep(20 * time.Millisecond)
		active.Add(-1)
		return "ok", nil
	})
	service, err := NewRunService(NewRunner(map[string]ports.Provider{"p": slow}),
		&memoryRuns{runs: make(map[string]entity.Run)}, nil, WithMaxParallel(2))
	if err != nil {
		t.Fatal(err)
	}
	t.Cleanup(func() { service.Close() })
	def := entity.Definition{Version: 1, ID: "fan", Steps: []entity.Step{}}
	for _, id := range []string{"s1", "s2", "s3", "s4", "s5"} {
		def.Steps = append(def.Steps, entity.Step{ID: id, Provider: "p", Prompt: "go", Needs: needs()})
	}
	id, err := service.Start(def, "brief", "")
	if err != nil {
		t.Fatal(err)
	}
	if run := waitRun(t, service, id, func(run entity.Run) bool { return run.State != entity.Running }); run.State != entity.Succeeded {
		t.Fatalf("run %s", run.State)
	}
	if peak.Load() != 2 {
		t.Fatalf("peak concurrency = %d, want 2", peak.Load())
	}
}

func TestParallelWatchSeparatesAgentText(t *testing.T) {
	release := make(chan struct{})
	var ready sync.WaitGroup
	ready.Add(2)
	agent := func(pieces ...string) ports.Provider {
		return streamFunc(func(ctx context.Context, _ string, onText func(string)) (string, error) {
			ready.Done()
			<-release
			for _, piece := range pieces {
				onText(piece)
			}
			return strings.Join(pieces, ""), nil
		})
	}
	service := newTestRunService(t, map[string]ports.Provider{
		"a": agent("a1 ", "a2 ", "a3"), "b": agent("b1 ", "b2"),
		"c": streamFunc(func(context.Context, string, func(string)) (string, error) { return "c", nil }),
	})
	id, err := service.Start(parallelDefinition(), "question", "")
	if err != nil {
		t.Fatal(err)
	}
	ready.Wait()
	ctx, cancel := context.WithCancel(context.Background())
	defer cancel()
	updates, err := service.Watch(ctx, id)
	if err != nil {
		t.Fatal(err)
	}
	close(release)
	live := map[int]string{}
	for update := range updates {
		if update.Snapshot != nil {
			live = map[int]string{}
			for i, attempt := range update.Snapshot.Attempts {
				live[i] = attempt.Output
			}
			if update.Snapshot.State != entity.Running {
				break
			}
		} else {
			live[update.Part] += update.Text
		}
		// Text must never mix: each attempt only ever holds its own agent's pieces.
		if strings.Contains(live[0], "b") || strings.Contains(live[1], "a") {
			t.Fatalf("agent text mixed: %v", live)
		}
	}
	if live[0] != "a1 a2 a3" || live[1] != "b1 b2" {
		t.Fatalf("final text = %v", live)
	}
}

func TestValidateNeeds(t *testing.T) {
	noop := streamFunc(func(context.Context, string, func(string)) (string, error) { return "", nil })
	service := newTestRunService(t, map[string]ports.Provider{"p": noop, "a": noop, "b": noop, "c": noop})
	step := func(id, prompt string, need *[]string) entity.Step {
		return entity.Step{ID: id, Provider: "p", Prompt: prompt, Needs: need}
	}
	cases := []struct {
		name  string
		steps []entity.Step
		want  string // empty means valid
	}{
		{"sequential steps may use any earlier output", []entity.Step{
			step("a", "x", nil), step("b", "x", nil), step("c", "{{ steps.a.output }}", nil)}, ""},
		{"parallel agents and a combine step", parallelDefinition().Steps, ""},
		{"output of an indirect prerequisite", []entity.Step{
			step("a", "x", needs()), step("b", "x", needs("a")), step("c", "{{ steps.a.output }}", needs("b"))}, ""},
		{"sibling output is not available", []entity.Step{
			step("a", "x", needs()), step("b", "{{ steps.a.output }}", needs())}, "invalid reference"},
		{"unknown step", []entity.Step{step("a", "x", needs("nope"))}, "unknown step"},
		{"step listed later", []entity.Step{step("a", "x", needs("b")), step("b", "x", needs())}, "listed before it"},
		{"self", []entity.Step{step("a", "x", needs("a"))}, "cannot need itself"},
		{"repeated need", []entity.Step{step("a", "x", nil), step("b", "x", needs("a", "a"))}, "more than once"},
		{"duplicate step ID", []entity.Step{step("a", "x", nil), step("a", "x", nil)}, "duplicate"},
	}
	for _, tc := range cases {
		err := service.Validate(entity.Definition{Version: 1, ID: "w", Steps: tc.steps})
		switch {
		case tc.want == "" && err != nil:
			t.Errorf("%s: unexpected error %v", tc.name, err)
		case tc.want != "" && (err == nil || !strings.Contains(err.Error(), tc.want)):
			t.Errorf("%s: error %v, want %q", tc.name, err, tc.want)
		}
	}
}
