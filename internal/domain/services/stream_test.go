package services

import (
	"context"
	"errors"
	"slices"
	"strings"
	"sync"
	"testing"
	"time"

	"runfoundry/internal/domain/entity"
	"runfoundry/internal/domain/ports"
)

type memoryRuns struct {
	mu   sync.Mutex
	runs map[string]entity.Run
}

func (m *memoryRuns) Save(run entity.Run) error {
	m.mu.Lock()
	defer m.mu.Unlock()
	run.Attempts = slices.Clone(run.Attempts)
	m.runs[run.ID] = run
	return nil
}

func (m *memoryRuns) SaveAttempt(run entity.Run, _ int) error { return m.Save(run) }

func (m *memoryRuns) Get(id string) (entity.Run, error) {
	m.mu.Lock()
	defer m.mu.Unlock()
	run, ok := m.runs[id]
	if !ok {
		return entity.Run{}, entity.ErrNotFound
	}
	run.Attempts = slices.Clone(run.Attempts)
	return run, nil
}

func (m *memoryRuns) List() ([]entity.Run, error) {
	m.mu.Lock()
	defer m.mu.Unlock()
	var runs []entity.Run
	for _, run := range m.runs {
		run.Attempts = nil
		runs = append(runs, run)
	}
	return runs, nil
}

func (m *memoryRuns) StepDurations(workflow string, perStep int) (map[string][]time.Duration, error) {
	m.mu.Lock()
	defer m.mu.Unlock()
	type sample struct {
		started  time.Time
		duration time.Duration
	}
	byStep := make(map[string][]sample)
	for _, run := range m.runs {
		if run.Definition.ID != workflow {
			continue
		}
		for _, attempt := range run.Attempts {
			if attempt.State != entity.Succeeded || attempt.StartedAt.IsZero() || attempt.FinishedAt.IsZero() {
				continue
			}
			id := run.Definition.Steps[attempt.Step].ID
			byStep[id] = append(byStep[id], sample{attempt.StartedAt, attempt.FinishedAt.Sub(attempt.StartedAt)})
		}
	}
	durations := make(map[string][]time.Duration)
	for id, samples := range byStep {
		slices.SortFunc(samples, func(a, b sample) int { return b.started.Compare(a.started) })
		for _, s := range samples[:min(len(samples), perStep)] {
			durations[id] = append(durations[id], s.duration)
		}
	}
	return durations, nil
}

// streamFunc is a provider that streams through onText.
type streamFunc func(ctx context.Context, prompt string, onText func(string)) (string, error)

func (f streamFunc) Generate(ctx context.Context, prompt string) (string, error) {
	return f(ctx, prompt, func(string) {})
}

func (f streamFunc) GenerateStream(ctx context.Context, prompt string, onText func(string)) (string, error) {
	return f(ctx, prompt, onText)
}

func newTestRunService(t *testing.T, providers map[string]ports.Provider) ports.RunService {
	t.Helper()
	service, err := NewRunService(NewRunner(providers), &memoryRuns{runs: make(map[string]entity.Run)}, nil)
	if err != nil {
		t.Fatal(err)
	}
	t.Cleanup(func() { service.Close() })
	return service
}

func waitRun(t *testing.T, service ports.RunService, id string, done func(entity.Run) bool) entity.Run {
	t.Helper()
	deadline := time.Now().Add(3 * time.Second)
	for {
		run, err := service.Get(id)
		if err != nil {
			t.Fatal(err)
		}
		if done(run) {
			return run
		}
		if time.Now().After(deadline) {
			t.Fatalf("run did not reach the expected state: %+v", run)
		}
		time.Sleep(5 * time.Millisecond)
	}
}

func lastAttempt(run entity.Run) entity.Attempt {
	if len(run.Attempts) == 0 {
		return entity.Attempt{}
	}
	return run.Attempts[len(run.Attempts)-1]
}

func TestRunStreamsAndKeepsPartialOutputOnTimeout(t *testing.T) {
	release := make(chan struct{})
	service := newTestRunService(t, map[string]ports.Provider{
		"slow": streamFunc(func(ctx context.Context, _ string, onText func(string)) (string, error) {
			onText("Hello ")
			onText("wor")
			close(release)
			<-ctx.Done()
			return "", ctx.Err()
		}),
	})
	def := entity.Definition{Version: 1, ID: "w", Steps: []entity.Step{
		{ID: "a", Provider: "slow", Prompt: "go", Timeout: "300ms"},
	}}
	id, err := service.Start(def, "brief", "")
	if err != nil {
		t.Fatal(err)
	}
	ctx, cancel := context.WithCancel(context.Background())
	defer cancel()
	updates, err := service.Watch(ctx, id)
	if err != nil {
		t.Fatal(err)
	}

	// While the step runs, Get returns the text generated so far.
	<-release
	running := waitRun(t, service, id, func(run entity.Run) bool { return lastAttempt(run).Output == "Hello wor" })
	if running.State != entity.Running || lastAttempt(running).State != entity.Running {
		t.Fatalf("expected a running attempt, got %+v", running)
	}

	// The watcher sees the same text, whichever way it was split between
	// snapshots and text updates, and then the failed attempt.
	var live string
	for update := range updates {
		if update.Snapshot != nil {
			attempt := lastAttempt(*update.Snapshot)
			live = attempt.Output
			if update.Snapshot.State == entity.Failed {
				break
			}
		} else {
			live += update.Text
		}
	}
	if live != "Hello wor" {
		t.Fatalf("watcher saw %q", live)
	}

	failed := waitRun(t, service, id, func(run entity.Run) bool { return run.State == entity.Failed })
	attempt := lastAttempt(failed)
	if attempt.State != entity.Failed || attempt.Output != "Hello wor" || !strings.Contains(attempt.Error, "deadline") {
		t.Fatalf("partial output was not kept: %+v", attempt)
	}
	if partial := failed.ContinuablePartials()[0]; partial != "Hello wor" {
		t.Fatalf("partial is not continuable: %q", partial)
	}
}

func TestRunContinueFromPartialOutput(t *testing.T) {
	var calls int
	var continuePrompt, nextPrompt string
	service := newTestRunService(t, map[string]ports.Provider{
		"writer": streamFunc(func(_ context.Context, prompt string, onText func(string)) (string, error) {
			calls++
			if calls == 1 {
				onText("Part one, ")
				return "", errors.New("connection reset")
			}
			continuePrompt = prompt
			onText("part two.")
			return "part two.", nil
		}),
		"reader": streamFunc(func(_ context.Context, prompt string, _ func(string)) (string, error) {
			nextPrompt = prompt
			return "done", nil
		}),
	})
	def := entity.Definition{Version: 1, ID: "w", Steps: []entity.Step{
		{ID: "a", Provider: "writer", Prompt: "Write {{ input.brief }}"},
		{ID: "b", Provider: "reader", Prompt: "Read: {{ steps.a.output }}"},
	}}
	id, err := service.Start(def, "a story", "")
	if err != nil {
		t.Fatal(err)
	}
	failed := waitRun(t, service, id, func(run entity.Run) bool { return run.State == entity.Failed })
	if lastAttempt(failed).Output != "Part one, " {
		t.Fatalf("partial output = %q", lastAttempt(failed).Output)
	}

	if err := service.Continue(id, ""); err != nil {
		t.Fatal(err)
	}
	done := waitRun(t, service, id, func(run entity.Run) bool { return run.State == entity.Succeeded })
	if !strings.HasPrefix(continuePrompt, "Write a story") || !strings.Contains(continuePrompt, "Part one, ") ||
		!strings.Contains(continuePrompt, "Continue exactly where it stops") {
		t.Fatalf("continue prompt = %q", continuePrompt)
	}
	if got := done.Attempts[1].Output; got != "Part one, part two." {
		t.Fatalf("continued output = %q", got)
	}
	if nextPrompt != "Read: Part one, part two." {
		t.Fatalf("next step got %q", nextPrompt)
	}
	// Nothing left to continue once the run succeeded.
	if err := service.Continue(id, ""); !errors.Is(err, entity.ErrState) {
		t.Fatalf("continue after success returned %v", err)
	}
}

func TestRunContinueNeedsPartialOutput(t *testing.T) {
	service := newTestRunService(t, map[string]ports.Provider{
		"broken": streamFunc(func(context.Context, string, func(string)) (string, error) {
			return "", errors.New("no output at all")
		}),
	})
	def := entity.Definition{Version: 1, ID: "w", Steps: []entity.Step{{ID: "a", Provider: "broken", Prompt: "go"}}}
	id, err := service.Start(def, "brief", "")
	if err != nil {
		t.Fatal(err)
	}
	waitRun(t, service, id, func(run entity.Run) bool { return run.State == entity.Failed })
	if err := service.Continue(id, ""); !errors.Is(err, entity.ErrState) {
		t.Fatalf("continue without partial output returned %v", err)
	}
	if err := service.Retry(id); err != nil {
		t.Fatalf("retry should still work: %v", err)
	}
}

func TestChatStreamsReplyAndKeepsPartialOnFailure(t *testing.T) {
	var calls int
	runner := NewRunner(map[string]ports.Provider{
		"bot": streamFunc(func(_ context.Context, _ string, onText func(string)) (string, error) {
			calls++
			onText("Hi ")
			onText("there")
			if calls == 2 {
				return "", errors.New("lost connection")
			}
			return "Hi there", nil
		}),
	})
	service, err := NewChatService(runner, &memoryChats{chats: make(map[string]entity.Chat)})
	if err != nil {
		t.Fatal(err)
	}
	defer service.Close()
	id, err := service.Create("bot", "hello")
	if err != nil {
		t.Fatal(err)
	}
	chat := waitChat(t, service, id)
	if reply := chat.Messages[len(chat.Messages)-1]; reply.State != entity.Succeeded || reply.Content != "Hi there" {
		t.Fatalf("reply = %+v", reply)
	}

	ctx, cancel := context.WithCancel(context.Background())
	defer cancel()
	updates, err := service.Watch(ctx, id)
	if err != nil {
		t.Fatal(err)
	}
	if first := <-updates; first.Snapshot == nil || len(first.Snapshot.Messages) != 2 {
		t.Fatalf("first update = %+v", first)
	}
	if err := service.Send(id, "again"); err != nil {
		t.Fatal(err)
	}
	var live string
	for update := range updates {
		if update.Snapshot != nil {
			reply := update.Snapshot.Messages[len(update.Snapshot.Messages)-1]
			live = reply.Content
			if len(update.Snapshot.Messages) == 4 && reply.State == entity.Failed {
				break
			}
		} else {
			live += update.Text
		}
	}
	if live != "Hi there" {
		t.Fatalf("watcher saw %q", live)
	}
	chat = waitChat(t, service, id)
	if reply := chat.Messages[3]; reply.State != entity.Failed || reply.Content != "Hi there" || reply.Error != "lost connection" {
		t.Fatalf("partial reply was not kept: %+v", reply)
	}
	// A failed partial reply is not sent back to the provider as history.
	prompt, err := (entity.Chat{Messages: append(chat.Messages, entity.Message{Role: entity.User, Content: "next"})}).Prompt()
	if err != nil || strings.Count(prompt, "Hi there") != 1 {
		t.Fatalf("history prompt = %q, %v", prompt, err)
	}
}

func TestWatchUnknownRun(t *testing.T) {
	service := newTestRunService(t, map[string]ports.Provider{})
	if _, err := service.Watch(context.Background(), "missing"); !errors.Is(err, entity.ErrNotFound) {
		t.Fatalf("watch of a missing run returned %v", err)
	}
}
