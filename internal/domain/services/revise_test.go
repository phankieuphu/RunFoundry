package services

import (
	"context"
	"errors"
	"strings"
	"sync"
	"testing"

	"runfoundry/internal/domain/entity"
	"runfoundry/internal/domain/ports"
)

func TestReviseChangesAStepAndRerunsWhatNeedsIt(t *testing.T) {
	var mu sync.Mutex
	var prompts []string
	service := newRetryService(t, map[string]ports.Provider{
		"p": providerFunc(func(_ context.Context, prompt string) (string, error) {
			mu.Lock()
			defer mu.Unlock()
			prompts = append(prompts, prompt)
			switch {
			case strings.Contains(prompt, "make it shorter"):
				return "short plan", nil
			case strings.HasPrefix(prompt, "build from "):
				return "built " + strings.TrimPrefix(prompt, "build from "), nil
			}
			return "long plan", nil
		}),
	})
	def := entity.Definition{Version: 1, ID: "w", Steps: []entity.Step{
		{ID: "plan", Provider: "p", Prompt: "plan it"},
		{ID: "build", Provider: "p", Prompt: "build from {{steps.plan.output}}"},
	}}
	id, err := service.Start(def, "brief", "")
	if err != nil {
		t.Fatal(err)
	}
	if run := waitRun(t, service, id, finished); run.State != entity.Succeeded {
		t.Fatalf("first run state = %s", run.State)
	}

	if err := service.Revise(id, "plan", "  "); !errors.Is(err, entity.ErrInvalid) {
		t.Fatalf("empty message: %v", err)
	}
	if err := service.Revise(id, "nope", "x"); !errors.Is(err, entity.ErrInvalid) {
		t.Fatalf("unknown step: %v", err)
	}
	if err := service.Revise(id, "plan", "make it shorter"); err != nil {
		t.Fatal(err)
	}
	run := waitRun(t, service, id, func(r entity.Run) bool { return finished(r) && len(r.Attempts) == 4 })
	if run.State != entity.Succeeded {
		t.Fatalf("revised run state = %s", run.State)
	}
	revised := run.Attempts[2]
	if revised.Step != 0 || revised.Instruction != "make it shorter" || revised.Output != "short plan" {
		t.Fatalf("revision attempt = %+v", revised)
	}
	if got := run.Outputs()["build"]; got != "built short plan" {
		t.Fatalf("build was not rerun on the revised plan: %q", got)
	}
	mu.Lock()
	revisionPrompt := prompts[2]
	mu.Unlock()
	// Without a session the provider gets the prompt, its answer and the change.
	for _, part := range []string{"plan it", "long plan", "make it shorter"} {
		if !strings.Contains(revisionPrompt, part) {
			t.Fatalf("revision prompt lacks %q:\n%s", part, revisionPrompt)
		}
	}
}

func TestReviseResumesTheStepSession(t *testing.T) {
	var mu sync.Mutex
	var resumed, prompts []string
	service := newRetryService(t, map[string]ports.Provider{
		"p": providerFunc(func(ctx context.Context, prompt string) (string, error) {
			mu.Lock()
			defer mu.Unlock()
			resumed = append(resumed, ports.ResumeSession(ctx))
			prompts = append(prompts, prompt)
			if record := ports.SessionRecorder(ctx); record != nil {
				record("sess-1")
			}
			return "answer", nil
		}),
	})
	def := entity.Definition{Version: 1, ID: "w", Steps: []entity.Step{{ID: "write", Provider: "p", Prompt: "write it"}}}
	id, err := service.Start(def, "brief", "")
	if err != nil {
		t.Fatal(err)
	}
	waitRun(t, service, id, finished)
	if err := service.Revise(id, "write", "add a title"); err != nil {
		t.Fatal(err)
	}
	waitRun(t, service, id, func(r entity.Run) bool { return finished(r) && len(r.Attempts) == 2 })
	mu.Lock()
	defer mu.Unlock()
	if resumed[1] != "sess-1" || !strings.Contains(prompts[1], "add a title") || strings.Contains(prompts[1], "write it") {
		t.Fatalf("revision did not resume the session: resumed %q, prompt %q", resumed[1], prompts[1])
	}
}

func TestReviseRefusesStepsWithoutAResult(t *testing.T) {
	service := newRetryService(t, map[string]ports.Provider{
		"p": providerFunc(func(context.Context, string) (string, error) { return "", errors.New("boom") }),
	})
	def := entity.Definition{Version: 1, ID: "w", Steps: []entity.Step{{ID: "a", Provider: "p", Prompt: "a"}}}
	id, err := service.Start(def, "brief", "")
	if err != nil {
		t.Fatal(err)
	}
	waitRun(t, service, id, finished)
	if err := service.Revise(id, "a", "fix it"); !errors.Is(err, entity.ErrState) {
		t.Fatalf("revising a failed step: %v", err)
	}
}
