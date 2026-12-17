package services

import (
	"context"
	"errors"
	"os"
	"path/filepath"
	"strings"
	"sync"
	"testing"

	"runfoundry/internal/domain/entity"
	"runfoundry/internal/domain/ports"
)

// sessionBot works in a session like Claude: it writes a file into its
// working folder, then fails the first time; later calls succeed.
type sessionBot struct {
	mu      sync.Mutex
	calls   int
	resumed []string
	dirs    []string
	prompts []string
}

func (b *sessionBot) Generate(ctx context.Context, prompt string) (string, error) {
	b.mu.Lock()
	b.calls++
	call := b.calls
	b.resumed = append(b.resumed, ports.ResumeSession(ctx))
	b.dirs = append(b.dirs, ports.WorkDir(ctx))
	b.prompts = append(b.prompts, prompt)
	b.mu.Unlock()
	if record := ports.SessionRecorder(ctx); record != nil {
		record("sess-1")
	}
	if call == 1 && ports.WorkDir(ctx) != "" {
		if err := os.WriteFile(filepath.Join(ports.WorkDir(ctx), "backend.go"), []byte("package main\n"), 0o644); err != nil {
			return "", err
		}
		return "", errors.New("context deadline exceeded")
	}
	if call == 1 {
		return "", errors.New("context deadline exceeded")
	}
	return "done", nil
}

func TestRunFolderKeepsWorkAndContinueResumesSession(t *testing.T) {
	bot := &sessionBot{}
	gh := &fakeGitHub{}
	runs := t.TempDir()
	service, err := NewRunService(NewRunner(map[string]ports.Provider{"claude": bot}),
		&memoryRuns{runs: make(map[string]entity.Run)}, nil, WithGitHub(gh), WithRunFolders(runs))
	if err != nil {
		t.Fatal(err)
	}
	t.Cleanup(func() { service.Close() })
	def := entity.Definition{Version: 1, ID: "w", Steps: []entity.Step{{ID: "build", Provider: "claude", Prompt: "build it"}}}
	id, err := service.StartWith(def, entity.RunInput{Brief: "brief", GitHubRepo: "owner/app"})
	if err != nil {
		t.Fatal(err)
	}
	run := waitRun(t, service, id, finished)
	folder := filepath.Join(runs, id)
	if run.State != entity.Failed || run.Workspace == "" || len(gh.clones) != 1 || !strings.HasSuffix(gh.clones[0], folder) {
		t.Fatalf("state %s, workspace %q, clones %v", run.State, run.Workspace, gh.clones)
	}
	// The failed step's work is still there, next to the clone.
	if _, err := os.Stat(filepath.Join(folder, "backend.go")); err != nil {
		t.Fatalf("work was lost: %v", err)
	}
	if _, ok := run.ContinuablePartials()[0]; run.Attempts[0].SessionID != "sess-1" || !ok {
		t.Fatalf("session not kept: %+v", run.Attempts[0])
	}

	if err := service.Continue(id, "build"); err != nil {
		t.Fatal(err)
	}
	run = waitRun(t, service, id, func(r entity.Run) bool { return finished(r) && len(r.Attempts) == 2 })
	bot.mu.Lock()
	defer bot.mu.Unlock()
	if run.State != entity.Succeeded || run.Attempts[1].Output != "done" {
		t.Fatalf("state %s, output %q", run.State, run.Attempts[1].Output)
	}
	if bot.resumed[1] != "sess-1" || bot.dirs[0] != bot.dirs[1] || !strings.Contains(bot.prompts[1], "Continue the same task") ||
		!strings.Contains(bot.prompts[1], "context deadline exceeded") {
		t.Fatalf("resumed %v, dirs %v, prompt %q", bot.resumed, bot.dirs, bot.prompts[1])
	}
}

func TestRunWithoutRunFoldersKeepsTemporaryFolders(t *testing.T) {
	bot := &sessionBot{}
	service := newTestRunService(t, map[string]ports.Provider{"claude": bot})
	def := entity.Definition{Version: 1, ID: "w", Steps: []entity.Step{{ID: "a", Provider: "claude", Prompt: "x"}}}
	id, err := service.Start(def, "brief", "")
	if err != nil {
		t.Fatal(err)
	}
	if run := waitRun(t, service, id, finished); run.Workspace != "" {
		t.Fatalf("workspace = %q, want none", run.Workspace)
	}
}

// The bug behind run d283: a step that "succeeded" in an earlier pass, then
// failed when rerun, must not count as done, and steps built on its old
// result must run again when it is continued.
func TestContinueAfterRerunRunsStaleStepsAgain(t *testing.T) {
	var mu sync.Mutex
	calls := map[string]int{}
	var resumed []string
	service := newRetryService(t, map[string]ports.Provider{
		"claude": providerFunc(func(ctx context.Context, prompt string) (string, error) {
			mu.Lock()
			defer mu.Unlock()
			// A resumed session gets a "continue" prompt; count it as its step.
			if id := ports.ResumeSession(ctx); id != "" {
				prompt = strings.TrimPrefix(id, "sess-")
			}
			calls[prompt]++
			ports.SessionRecorder(ctx)("sess-" + prompt)
			if prompt == "build" {
				resumed = append(resumed, ports.ResumeSession(ctx))
				if calls[prompt] == 2 {
					return "", errors.New("context deadline exceeded")
				}
			}
			// Like run d283: the first pass fails at the end.
			if prompt == "pr" && calls[prompt] == 1 {
				return "", errors.New("no commits to open a pull request from")
			}
			return prompt + " ok", nil
		}),
	})
	def := entity.Definition{Version: 1, ID: "w", Steps: []entity.Step{
		{ID: "plan", Provider: "claude", Prompt: "plan"},
		{ID: "build", Provider: "claude", Prompt: "build"},
		{ID: "push", Provider: "claude", Prompt: "push"},
		{ID: "pr", Provider: "claude", Prompt: "pr"},
	}}
	id, err := service.Start(def, "brief", "")
	if err != nil {
		t.Fatal(err)
	}
	waitRun(t, service, id, finished)
	// Rerun from plan: build times out this time, so push never reruns.
	if err := service.RetryStep(id, "plan", false); err != nil {
		t.Fatal(err)
	}
	run := waitRun(t, service, id, func(r entity.Run) bool { return finished(r) && len(r.Attempts) == 6 })
	if run.State != entity.Failed || calls["push"] != 1 {
		t.Fatalf("state = %s", run.State)
	}
	if outputs := run.Outputs(); outputs["build"] != "" || outputs["push"] != "" {
		t.Fatalf("stale results still count as done: %v", outputs)
	}
	if stale := run.Stale(); !stale[2] {
		t.Fatalf("push should be stale: %v", stale)
	}
	if err := service.Continue(id, "build"); err != nil {
		t.Fatal(err)
	}
	run = waitRun(t, service, id, func(r entity.Run) bool { return finished(r) && len(r.Attempts) == 9 })
	mu.Lock()
	defer mu.Unlock()
	if run.State != entity.Succeeded || calls["build"] != 3 || calls["push"] != 2 || calls["pr"] != 2 || resumed[2] != "sess-build" {
		t.Fatalf("state %s, calls %v, resumed %v", run.State, calls, resumed)
	}
}
