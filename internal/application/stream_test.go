package application_test

import (
	"bufio"
	"context"
	"encoding/json"
	"net/http"
	"net/http/httptest"
	"strings"
	"testing"
	"testing/fstest"
	"time"

	database_provider "ai-workflow-runner/internal/adapters/database/provider"
	"ai-workflow-runner/internal/adapters/http/handler"
	"ai-workflow-runner/internal/adapters/repository"
	"ai-workflow-runner/internal/adapters/yaml"
	"ai-workflow-runner/internal/domain/ports"
	"ai-workflow-runner/internal/domain/services"
)

type streamProvider func(ctx context.Context, prompt string, onText func(string)) (string, error)

func (f streamProvider) Generate(ctx context.Context, prompt string) (string, error) {
	return f(ctx, prompt, func(string) {})
}

func (f streamProvider) GenerateStream(ctx context.Context, prompt string, onText func(string)) (string, error) {
	return f(ctx, prompt, onText)
}

type sseEvent struct {
	name string
	data string
}

// readEvents parses a server-sent event stream into events until it ends.
func readEvents(body *bufio.Reader, events chan<- sseEvent) {
	defer close(events)
	var event sseEvent
	for {
		line, err := body.ReadString('\n')
		if err != nil {
			return
		}
		line = strings.TrimRight(line, "\n")
		switch {
		case line == "":
			if event.name != "" {
				events <- event
			}
			event = sseEvent{}
		case strings.HasPrefix(line, "event: "):
			event.name = strings.TrimPrefix(line, "event: ")
		case strings.HasPrefix(line, "data: "):
			event.data = strings.TrimPrefix(line, "data: ")
		}
	}
}

func TestRunEventStream(t *testing.T) {
	dsn, schema := testDatabase(t)
	store, err := database_provider.NewPostgresClient(context.Background(), dsn, schema)
	if err != nil {
		t.Fatal(err)
	}
	defer store.Close()
	release := make(chan struct{})
	runner := services.NewRunner(map[string]ports.Provider{
		"writer": streamProvider(func(ctx context.Context, _ string, onText func(string)) (string, error) {
			onText("Hello")
			onText(", world")
			select {
			case <-release:
			case <-ctx.Done():
				return "", ctx.Err()
			}
			return "Hello, world", nil
		}),
	})
	runs, err := services.NewRunService(runner, repository.NewRunRepository(store.DB), nil)
	if err != nil {
		t.Fatal(err)
	}
	defer runs.Close()
	workflows, err := services.NewWorkflowService(yaml.NewRepository(fstest.MapFS{
		"w.yaml": {Data: []byte("version: 1\nid: w\nsteps:\n  - id: a\n    provider: writer\n    prompt: '{{ input.brief }}'\n")},
	}, t.TempDir()), runs.ValidateWith)
	if err != nil {
		t.Fatal(err)
	}

	server := httptest.NewUnstartedServer(nil)
	server.Config.Handler = handler.New(server.Listener.Addr().String(), handler.Options{Runs: runs, Workflows: workflows})
	server.Start()
	defer server.Close()

	post := func(path, body string) *http.Response {
		t.Helper()
		res, err := http.Post(server.URL+path, "application/json", strings.NewReader(body))
		if err != nil {
			t.Fatal(err)
		}
		res.Body.Close()
		return res
	}
	id := func() string {
		res, err := http.Post(server.URL+"/api/runs", "application/json",
			strings.NewReader(`{"workflow":"w","inputs":{"brief":"hi"}}`))
		if err != nil {
			t.Fatal(err)
		}
		defer res.Body.Close()
		var started struct{ ID string }
		if err := json.NewDecoder(res.Body).Decode(&started); err != nil || started.ID == "" {
			t.Fatalf("start returned %d, %v", res.StatusCode, err)
		}
		return started.ID
	}()

	if res, err := http.Get(server.URL + "/api/runs/missing/events"); err != nil || res.StatusCode != http.StatusNotFound {
		t.Fatalf("events for a missing run returned %v, %v", res.StatusCode, err)
	}

	ctx, cancel := context.WithTimeout(context.Background(), 5*time.Second)
	defer cancel()
	req, _ := http.NewRequestWithContext(ctx, "GET", server.URL+"/api/runs/"+id+"/events", nil)
	res, err := http.DefaultClient.Do(req)
	if err != nil {
		t.Fatal(err)
	}
	defer res.Body.Close()
	if res.StatusCode != http.StatusOK || res.Header.Get("Content-Type") != "text/event-stream" {
		t.Fatalf("events returned %d %q", res.StatusCode, res.Header.Get("Content-Type"))
	}
	events := make(chan sseEvent)
	go readEvents(bufio.NewReader(res.Body), events)

	type runEvent struct {
		State    string
		Attempts []struct{ State, Output string }
	}
	var live string
	var final runEvent
	released := false
	for event := range events {
		switch event.name {
		case "snapshot":
			var run runEvent
			if err := json.Unmarshal([]byte(event.data), &run); err != nil {
				t.Fatal(err)
			}
			if n := len(run.Attempts); n > 0 {
				live = run.Attempts[n-1].Output
			}
			final = run
		case "text":
			var text struct{ Text string }
			if err := json.Unmarshal([]byte(event.data), &text); err != nil {
				t.Fatal(err)
			}
			live += text.Text
		default:
			t.Fatalf("unexpected event %q", event.name)
		}
		if live == "Hello, world" && !released {
			released = true
			close(release)
		}
		if final.State == "succeeded" {
			break
		}
	}
	if !released || final.State != "succeeded" || live != "Hello, world" {
		t.Fatalf("stream ended with %q, state %q", live, final.State)
	}

	// The run succeeded, so there is no partial output to continue.
	if res := post("/api/runs/"+id+"/continue", ""); res.StatusCode != http.StatusConflict {
		t.Fatalf("continue returned %d", res.StatusCode)
	}
}
