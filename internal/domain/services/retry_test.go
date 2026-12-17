package services

import (
	"context"
	"errors"
	"fmt"
	"strings"
	"sync"
	"testing"
	"time"

	"runfoundry/internal/domain/entity"
	"runfoundry/internal/domain/ports"
)

func intPtr(n int) *int { return &n }

// flaky fails its first `failures` calls, then answers "ok".
type flaky struct {
	mu       sync.Mutex
	failures int
	calls    int
	models   []ports.Model
}

func (f *flaky) Generate(ctx context.Context, prompt string) (string, error) {
	f.mu.Lock()
	defer f.mu.Unlock()
	f.calls++
	f.models = append(f.models, ports.ModelOf(ctx))
	if f.calls <= f.failures {
		return "", errors.New("temporary outage")
	}
	return "ok", nil
}

func newRetryService(t *testing.T, providers map[string]ports.Provider) *RunService {
	t.Helper()
	service := newTestRunService(t, providers).(*RunService)
	service.retryDelay = func(int) time.Duration { return time.Millisecond }
	return service
}

func finished(run entity.Run) bool {
	return run.State == entity.Succeeded || run.State == entity.Failed
}

func TestStepRetriesAutomaticallyUntilItSucceeds(t *testing.T) {
	bot := &flaky{failures: 2}
	service := newRetryService(t, map[string]ports.Provider{"p": bot})
	def := entity.Definition{Version: 1, ID: "w", Steps: []entity.Step{
		{ID: "a", Provider: "p", Prompt: "x", Retries: intPtr(2)},
	}}
	id, err := service.Start(def, "brief", "")
	if err != nil {
		t.Fatal(err)
	}
	run := waitRun(t, service, id, finished)
	if run.State != entity.Succeeded {
		t.Fatalf("state = %s, want succeeded", run.State)
	}
	if len(run.Attempts) != 3 || run.Attempts[0].State != entity.Failed || run.Attempts[2].State != entity.Succeeded {
		t.Fatalf("attempts = %+v", run.Attempts)
	}
	var logged bool
	for _, entry := range run.Attempts[0].Logs {
		logged = logged || strings.Contains(entry.Message, "Retrying automatically")
	}
	if !logged {
		t.Fatal("first attempt does not log the retry")
	}
}

func TestWorkflowRetriesApplyAndRunFailsWhenExhausted(t *testing.T) {
	bot := &flaky{failures: 10}
	service := newRetryService(t, map[string]ports.Provider{"p": bot})
	def := entity.Definition{Version: 1, ID: "w", Retries: 2, Steps: []entity.Step{
		{ID: "a", Provider: "p", Prompt: "x"},
		{ID: "b", Provider: "p", Prompt: "x", Retries: intPtr(0)},
	}}
	id, err := service.Start(def, "brief", "")
	if err != nil {
		t.Fatal(err)
	}
	run := waitRun(t, service, id, finished)
	if run.State != entity.Failed {
		t.Fatalf("state = %s, want failed", run.State)
	}
	// Step a runs once plus two retries; b never starts.
	if len(run.Attempts) != 3 || bot.calls != 3 {
		t.Fatalf("attempts = %d, calls = %d, want 3", len(run.Attempts), bot.calls)
	}
}

func TestStepModelReachesProvider(t *testing.T) {
	bot := &flaky{}
	service := newRetryService(t, map[string]ports.Provider{"p": bot})
	def := entity.Definition{Version: 1, ID: "w", Steps: []entity.Step{
		{ID: "a", Provider: "p", Prompt: "x", Model: "gemini-4-neon-medium", Effort: "low"},
	}}
	id, err := service.Start(def, "brief", "")
	if err != nil {
		t.Fatal(err)
	}
	run := waitRun(t, service, id, finished)
	want := ports.Model{Name: "gemini-4-neon-medium", Effort: "low"}
	if run.State != entity.Succeeded || len(bot.models) != 1 || bot.models[0] != want {
		t.Fatalf("state %s, models %+v", run.State, bot.models)
	}
	if !strings.Contains(run.Attempts[0].Logs[0].Message, "model=gemini-4-neon-medium, effort=low") {
		t.Fatalf("start log = %q", run.Attempts[0].Logs[0].Message)
	}
}

func TestValidateModelAndRetries(t *testing.T) {
	service := newRetryService(t, map[string]ports.Provider{"p": &flaky{}})
	cases := []struct {
		name string
		def  entity.Definition
		want string
	}{
		{"unknown effort", entity.Definition{Version: 1, ID: "w", Steps: []entity.Step{
			{ID: "a", Provider: "p", Prompt: "x", Effort: "turbo"}}}, "effort must be one of"},
		{"model that looks like a flag", entity.Definition{Version: 1, ID: "w", Steps: []entity.Step{
			{ID: "a", Provider: "p", Prompt: "x", Model: "--dangerously-skip-permissions"}}}, "invalid model"},
		{"model on a run workflow step", entity.Definition{Version: 1, ID: "w", Steps: []entity.Step{
			{ID: "a", Uses: "child", Model: "opus"}}}, "only for agent steps"},
		{"step retries too high", entity.Definition{Version: 1, ID: "w", Steps: []entity.Step{
			{ID: "a", Provider: "p", Prompt: "x", Retries: intPtr(6)}}}, "retries must be between"},
		{"workflow retries negative", entity.Definition{Version: 1, ID: "w", Retries: -1, Steps: []entity.Step{
			{ID: "a", Provider: "p", Prompt: "x"}}}, "retries must be between"},
	}
	for _, tc := range cases {
		err := service.Validate(tc.def)
		if err == nil || !strings.Contains(err.Error(), tc.want) {
			t.Errorf("%s: err = %v, want %q", tc.name, err, tc.want)
		}
	}
}

func TestExpandedStepsInheritRetries(t *testing.T) {
	child := entity.Definition{Version: 1, ID: "child", Steps: []entity.Step{
		{ID: "x", Provider: "p", Prompt: "x"},
		{ID: "y", Provider: "p", Prompt: "y", Retries: intPtr(0)},
	}}
	childWithDefault := child
	childWithDefault.ID, childWithDefault.Retries = "child2", 4
	workflows := &catalog{defs: map[string]entity.Definition{"child": child, "child2": childWithDefault}}
	parent := entity.Definition{Version: 1, ID: "parent", Retries: 1, Steps: []entity.Step{
		{ID: "plain", Uses: "child"},
		{ID: "override", Uses: "child", Retries: intPtr(3)},
		{ID: "own", Uses: "child2"},
	}}
	out, err := expand(parent, workflows.lookup)
	if err != nil {
		t.Fatal(err)
	}
	want := map[string]int{
		"plain/x": 1, "plain/y": 0, // the parent's default
		"override/x": 3, "override/y": 0, // the Run workflow step's retries
		"own/x": 4, "own/y": 0, // the child's own default
	}
	for i, step := range out.Steps {
		if expected, ok := want[step.ID]; ok && out.RetriesOf(i) != expected {
			t.Errorf("%s retries = %d, want %d", step.ID, out.RetriesOf(i), expected)
		}
	}
}

func TestEstimatesUseMedianOfSucceededAttempts(t *testing.T) {
	repo := &memoryRuns{runs: make(map[string]entity.Run)}
	service, err := NewRunService(NewRunner(map[string]ports.Provider{"p": &flaky{}}), repo, nil)
	if err != nil {
		t.Fatal(err)
	}
	t.Cleanup(func() { service.Close() })
	base := time.Date(2026, 12, 1, 9, 0, 0, 0, time.UTC)
	steps := []entity.Step{{ID: "plan"}, {ID: "build"}}
	add := func(id, workflow string, step int, state entity.State, seconds int, startOffset time.Duration) {
		run, err := repo.Get(id)
		if err != nil {
			run = entity.Run{ID: id, Definition: entity.Definition{ID: workflow, Steps: steps}}
		}
		start := base.Add(startOffset)
		run.Attempts = append(run.Attempts, entity.Attempt{Step: step, State: state,
			StartedAt: start, FinishedAt: start.Add(time.Duration(seconds) * time.Second)})
		repo.Save(run)
	}
	add("r1", "w", 0, entity.Succeeded, 40, 0)
	add("r2", "w", 0, entity.Succeeded, 50, time.Hour)
	add("r3", "w", 0, entity.Succeeded, 300, 2*time.Hour) // one slow run barely moves the median
	add("r3", "w", 1, entity.Failed, 5, 2*time.Hour)      // failed attempts don't count
	add("r4", "other", 0, entity.Succeeded, 999, 0)       // nor other workflows

	estimates, err := service.Estimates("w")
	if err != nil {
		t.Fatal(err)
	}
	if got := estimates["plan"]; got.Duration != 50*time.Second || got.Samples != 3 {
		t.Fatalf("plan estimate = %+v", got)
	}
	if _, ok := estimates["build"]; ok {
		t.Fatal("a step that never succeeded has an estimate")
	}
}

func TestRetryStepRunsOnlyThatStepAndWhatNeedsIt(t *testing.T) {
	var mu sync.Mutex
	calls := map[string]int{}
	broken := map[string]bool{"b": true, "d": true}
	service := newRetryService(t, map[string]ports.Provider{
		"p": providerFunc(func(_ context.Context, prompt string) (string, error) {
			mu.Lock()
			defer mu.Unlock()
			calls[prompt]++
			if broken[prompt] {
				return "", errors.New("boom")
			}
			return prompt + " ok", nil
		}),
	})
	// a and b run in parallel, c needs both; d is a separate branch.
	def := entity.Definition{Version: 1, ID: "w", Steps: []entity.Step{
		{ID: "a", Provider: "p", Prompt: "a", Needs: needs()},
		{ID: "b", Provider: "p", Prompt: "b", Needs: needs()},
		{ID: "c", Provider: "p", Prompt: "c", Needs: needs("a", "b")},
		{ID: "d", Provider: "p", Prompt: "d", Needs: needs()},
	}}
	id, err := service.Start(def, "brief", "")
	if err != nil {
		t.Fatal(err)
	}
	if run := waitRun(t, service, id, finished); run.State != entity.Failed {
		t.Fatalf("first run state = %s", run.State)
	}

	if err := service.RetryStep(id, "c", false); !errors.Is(err, entity.ErrState) {
		t.Fatalf("retrying a step whose need failed: %v", err)
	}
	if err := service.RetryStep(id, "nope", false); !errors.Is(err, entity.ErrInvalid) {
		t.Fatalf("retrying an unknown step: %v", err)
	}

	mu.Lock()
	broken["b"] = false
	mu.Unlock()
	if err := service.RetryStep(id, "b", false); err != nil {
		t.Fatal(err)
	}
	run := waitRun(t, service, id, func(run entity.Run) bool { return finished(run) && len(run.Attempts) > 4 })
	mu.Lock()
	defer mu.Unlock()
	// b ran again and c ran after it; a kept its output and d was left alone.
	if calls["a"] != 1 || calls["b"] != 2 || calls["c"] != 1 || calls["d"] != 1 {
		t.Fatalf("calls = %v", calls)
	}
	outputs := run.Outputs()
	if outputs["c"] != "c ok" || run.State != entity.Failed {
		t.Fatalf("state %s, outputs %v", run.State, outputs)
	}
}

func TestRetryStepRerunsASucceededStepAndEverythingAfterIt(t *testing.T) {
	var mu sync.Mutex
	calls := map[string]int{}
	service := newRetryService(t, map[string]ports.Provider{
		"p": providerFunc(func(_ context.Context, prompt string) (string, error) {
			mu.Lock()
			defer mu.Unlock()
			calls[prompt]++
			if prompt == "publish" && calls[prompt] == 1 {
				return "", errors.New("nothing to publish")
			}
			return fmt.Sprintf("%s v%d", prompt, calls[prompt]), nil
		}),
	})
	def := entity.Definition{Version: 1, ID: "w", Steps: []entity.Step{
		{ID: "plan", Provider: "p", Prompt: "plan"},
		{ID: "build", Provider: "p", Prompt: "build"},
		{ID: "publish", Provider: "p", Prompt: "publish"},
	}}
	id, err := service.Start(def, "brief", "")
	if err != nil {
		t.Fatal(err)
	}
	waitRun(t, service, id, finished)
	// build "succeeded" but its work is wrong: rerun it and what follows.
	if err := service.RetryStep(id, "build", false); err != nil {
		t.Fatal(err)
	}
	run := waitRun(t, service, id, func(r entity.Run) bool { return finished(r) && len(r.Attempts) == 5 })
	mu.Lock()
	defer mu.Unlock()
	if run.State != entity.Succeeded || calls["plan"] != 1 || calls["build"] != 2 || calls["publish"] != 2 {
		t.Fatalf("state %s, calls %v", run.State, calls)
	}
	if outputs := run.Outputs(); outputs["build"] != "build v2" || outputs["plan"] != "plan v1" {
		t.Fatalf("outputs %v", outputs)
	}
}

func TestReportedFailure(t *testing.T) {
	cases := map[string]string{
		"```text\nPUBLISH_STATUS: BLOCKED. Nothing was committed\n```": "PUBLISH_STATUS: BLOCKED",
		"```text\nRETRY_STATUS: FAILED\n\nSUMMARY ...":                 "RETRY_STATUS: FAILED",
		"**STATUS: BLOCKED**\nno repo":                                 "STATUS: BLOCKED",
		"RETRY_STATUS: NOT_NEEDED\nall good":                           "",
		"## Goal summary\nBuild it. Report STATUS: BLOCKED if stuck.":  "",
		"Done.\n\nstatus: blocked is lowercase prose":                  "",
	}
	for output, want := range cases {
		if got := reportedFailure(output); got != want {
			t.Errorf("reportedFailure(%q) = %q, want %q", output, got, want)
		}
	}
}

func TestStepReportingBlockedFailsAndAutoRetryResumesSession(t *testing.T) {
	var mu sync.Mutex
	var resumed []string
	calls := 0
	service := newRetryService(t, map[string]ports.Provider{
		"claude": providerFunc(func(ctx context.Context, _ string) (string, error) {
			mu.Lock()
			defer mu.Unlock()
			calls++
			resumed = append(resumed, ports.ResumeSession(ctx))
			ports.SessionRecorder(ctx)("sess-9")
			if calls == 1 {
				return "```text\nSTATUS: BLOCKED\nthe build is broken\n```", nil
			}
			return "built", nil
		}),
	})
	def := entity.Definition{Version: 1, ID: "w", Steps: []entity.Step{
		{ID: "build", Provider: "claude", Prompt: "build", Retries: intPtr(1)},
		{ID: "ship", Provider: "claude", Prompt: "ship {{ steps.build.output }}"},
	}}
	id, err := service.Start(def, "brief", "")
	if err != nil {
		t.Fatal(err)
	}
	run := waitRun(t, service, id, finished)
	mu.Lock()
	defer mu.Unlock()
	if run.State != entity.Succeeded || run.Attempts[0].State != entity.Failed ||
		!strings.Contains(run.Attempts[0].Error, "STATUS: BLOCKED") || run.Attempts[0].Output == "" {
		t.Fatalf("state %s, first attempt %+v", run.State, run.Attempts[0])
	}
	// The automatic retry resumed the session instead of starting over.
	if len(resumed) < 2 || resumed[0] != "" || resumed[1] != "sess-9" {
		t.Fatalf("resumed = %v", resumed)
	}
}

func TestRetryStepWhileOtherStepsStillRun(t *testing.T) {
	release := make(chan struct{})
	var mu sync.Mutex
	calls := 0
	service := newRetryService(t, map[string]ports.Provider{
		"slow": providerFunc(func(context.Context, string) (string, error) {
			<-release
			return "slow done", nil
		}),
		"fails once": providerFunc(func(context.Context, string) (string, error) {
			mu.Lock()
			defer mu.Unlock()
			calls++
			if calls == 1 {
				return "", errors.New("boom")
			}
			return "fast done", nil
		}),
		"p": providerFunc(func(context.Context, string) (string, error) { return "after", nil }),
	})
	def := entity.Definition{Version: 1, ID: "w", Steps: []entity.Step{
		{ID: "slow", Provider: "slow", Prompt: "x", Needs: needs()},
		{ID: "fast", Provider: "fails once", Prompt: "x", Needs: needs()},
		{ID: "after", Provider: "p", Prompt: "x", Needs: needs("fast")},
	}}
	var once sync.Once
	t.Cleanup(func() { once.Do(func() { close(release) }) })
	id, err := service.Start(def, "brief", "")
	if err != nil {
		t.Fatal(err)
	}
	waitRun(t, service, id, func(run entity.Run) bool {
		return len(run.Attempts) == 2 && run.Attempts[1].State == entity.Failed
	})
	if err := service.RetryStep(id, "slow", false); !errors.Is(err, entity.ErrState) {
		t.Fatalf("retrying a running step: %v", err)
	}
	if err := service.RetryStep(id, "fast", false); err != nil {
		t.Fatalf("retry while running: %v", err)
	}
	// The retried step and the step that needs it finish before slow does.
	waitRun(t, service, id, func(run entity.Run) bool {
		outputs := run.Outputs()
		return outputs["fast"] == "fast done" && outputs["after"] == "after"
	})
	once.Do(func() { close(release) })
	if run := waitRun(t, service, id, finished); run.State != entity.Succeeded {
		t.Fatalf("state %s", run.State)
	}
}

func TestPauseStopsRunAndResumeFinishesIt(t *testing.T) {
	var mu sync.Mutex
	calls := 0
	started := make(chan struct{}, 1)
	service := newRetryService(t, map[string]ports.Provider{
		"p": providerFunc(func(ctx context.Context, prompt string) (string, error) {
			mu.Lock()
			calls++
			first := calls == 1
			mu.Unlock()
			if first {
				started <- struct{}{}
				<-ctx.Done() // runs until paused
				return "", ctx.Err()
			}
			return "done: " + prompt, nil
		}),
	})
	def := entity.Definition{Version: 1, ID: "w", Steps: []entity.Step{
		{ID: "a", Provider: "p", Prompt: "a"},
		{ID: "b", Provider: "p", Prompt: "b"},
	}}
	id, err := service.Start(def, "brief", "")
	if err != nil {
		t.Fatal(err)
	}
	<-started
	if err := service.Resume(id); !errors.Is(err, entity.ErrState) {
		t.Fatalf("resume of a running run: %v", err)
	}
	if err := service.Pause(id); err != nil {
		t.Fatal(err)
	}
	run := waitRun(t, service, id, func(run entity.Run) bool { return run.State != entity.Running })
	if run.State != entity.Paused || run.Attempts[0].State != entity.Paused {
		t.Fatalf("run %s, attempt %s", run.State, run.Attempts[0].State)
	}
	if err := service.Resume(id); err != nil {
		t.Fatal(err)
	}
	run = waitRun(t, service, id, func(run entity.Run) bool { return run.State != entity.Running })
	if run.State != entity.Succeeded || len(run.Attempts) != 3 {
		t.Fatalf("state %s after %d attempts", run.State, len(run.Attempts))
	}
	if err := service.Resume(id); !errors.Is(err, entity.ErrState) {
		t.Fatalf("resume of a finished run: %v", err)
	}
}
