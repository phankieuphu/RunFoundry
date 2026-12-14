package services

import (
	"context"
	"errors"
	"strings"
	"sync"
	"testing"
	"time"

	"runfoundry/internal/domain/entity"
	"runfoundry/internal/domain/ports"
)

func TestCleanTitle(t *testing.T) {
	cases := map[string]string{
		"Hotel Booking Backend Plan":          "Hotel Booking Backend Plan",
		"\n\"Hotel Booking Backend Plan.\"\n": "Hotel Booking Backend Plan",
		"**Title:** Kế hoạch đặt phòng":       "Kế hoạch đặt phòng",
		"# Parallel PR review\nmore text":     "Parallel PR review",
		"   \n  ":                             "",
	}
	for reply, want := range cases {
		if got := cleanTitle(reply); got != want {
			t.Errorf("cleanTitle(%q) = %q, want %q", reply, got, want)
		}
	}
}

func TestTitlerUsesFastestProviderWithCheapModel(t *testing.T) {
	var got ports.Model
	var prompt string
	runner := NewRunner(map[string]ports.Provider{
		"codex": providerFunc(func(context.Context, string) (string, error) { return "", errors.New("not this one") }),
		"claude": providerFunc(func(ctx context.Context, p string) (string, error) {
			got, prompt = ports.ModelOf(ctx), p
			return "\"Hotel booking API\"", nil
		}),
	})
	title, err := NewTitler(runner)(context.Background(), "Build a hotel booking backend with Go")
	if err != nil || title != "Hotel booking API" {
		t.Fatalf("title %q, err %v", title, err)
	}
	if got.Name != "haiku" || got.Effort != "low" || !strings.Contains(prompt, "hotel booking backend") {
		t.Fatalf("model %+v, prompt %q", got, prompt)
	}
}

func TestRunGetsBriefTitleThenAITitleWhileRunning(t *testing.T) {
	release := make(chan struct{})
	service, err := NewRunService(NewRunner(map[string]ports.Provider{
		"p": providerFunc(func(ctx context.Context, _ string) (string, error) {
			<-release
			return "done", nil
		}),
	}), &memoryRuns{runs: make(map[string]entity.Run)}, nil,
		WithTitler(func(context.Context, string) (string, error) { return "Short AI title", nil }))
	if err != nil {
		t.Fatal(err)
	}
	t.Cleanup(func() { service.Close() })
	def := entity.Definition{Version: 1, ID: "w", Steps: []entity.Step{{ID: "a", Provider: "p", Prompt: "x"}}}
	id, err := service.Start(def, "Please   build the hotel booking backend", "")
	if err != nil {
		t.Fatal(err)
	}
	// The AI title is saved while the step is still running...
	waitRun(t, service, id, func(run entity.Run) bool { return run.Title == "Short AI title" })
	close(release)
	// ...and the run's later saves keep it.
	run := waitRun(t, service, id, finished)
	if run.Title != "Short AI title" || run.State != entity.Succeeded {
		t.Fatalf("title %q, state %s", run.Title, run.State)
	}
}

func TestRunWithoutTitlerKeepsBriefTitle(t *testing.T) {
	service := newTestRunService(t, map[string]ports.Provider{"p": &flaky{}})
	def := entity.Definition{Version: 1, ID: "w", Steps: []entity.Step{{ID: "a", Provider: "p", Prompt: "x"}}}
	id, err := service.Start(def, "Please   build the hotel booking backend", "")
	if err != nil {
		t.Fatal(err)
	}
	if run := waitRun(t, service, id, finished); run.Title != "Please build the hotel booking backend" {
		t.Fatalf("title = %q", run.Title)
	}
}

func TestChatGetsAITitleAfterFirstReplyOnly(t *testing.T) {
	var mu sync.Mutex
	var asked []string
	runner := NewRunner(map[string]ports.Provider{
		"echo": providerFunc(func(context.Context, string) (string, error) { return "an answer", nil }),
	})
	service, err := NewChatService(runner, &memoryChats{chats: make(map[string]entity.Chat)},
		WithChatTitler(func(_ context.Context, text string) (string, error) {
			mu.Lock()
			defer mu.Unlock()
			asked = append(asked, text)
			return "Booking backend question", nil
		}))
	if err != nil {
		t.Fatal(err)
	}
	defer service.Close()
	id, err := service.Create("echo", "how do I design a booking backend?")
	if err != nil {
		t.Fatal(err)
	}
	if chat := waitChat(t, service, id); chat.Title == "" {
		t.Fatal("chat has no first-message title")
	}
	deadline := time.Now().Add(2 * time.Second)
	for {
		chat, err := service.Get(id)
		if err != nil {
			t.Fatal(err)
		}
		if chat.Title == "Booking backend question" {
			break
		}
		if time.Now().After(deadline) {
			t.Fatalf("title = %q", chat.Title)
		}
		time.Sleep(5 * time.Millisecond)
	}
	if err := service.Send(id, "and the database?"); err != nil {
		t.Fatal(err)
	}
	chat := waitChat(t, service, id)
	mu.Lock()
	defer mu.Unlock()
	if chat.Title != "Booking backend question" || len(asked) != 1 || !strings.Contains(asked[0], "booking backend?") {
		t.Fatalf("title %q, titler calls %q", chat.Title, asked)
	}
}
