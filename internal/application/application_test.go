package application_test

import (
	"context"
	"errors"
	"net/http"
	"net/http/httptest"
	"net/url"
	"path/filepath"
	"strings"
	"testing"
	"testing/fstest"
	"time"

	database_provider "ai-workflow-runner/internal/adapters/database/provider"
	"ai-workflow-runner/internal/adapters/http/handler"
	"ai-workflow-runner/internal/adapters/repository"
	"ai-workflow-runner/internal/adapters/yaml"
	"ai-workflow-runner/internal/domain/entity"
	"ai-workflow-runner/internal/domain/ports"
	"ai-workflow-runner/internal/domain/services"
)

type testProvider func(context.Context, string) (string, error)

func (f testProvider) Generate(ctx context.Context, prompt string) (string, error) {
	return f(ctx, prompt)
}

func TestWorkflowRetryAndExport(t *testing.T) {
	store, err := database_provider.NewSQLiteClient(filepath.Join(t.TempDir(), "runs.db"))
	if err != nil {
		t.Fatal(err)
	}
	defer store.Close()
	var firstCalls, secondCalls int
	runner := services.NewRunner(map[string]ports.Provider{
		"first": testProvider(func(_ context.Context, prompt string) (string, error) {
			firstCalls++
			if prompt != "Brief: test <script>" {
				return "", errors.New("brief was not rendered")
			}
			return "outline {{ input.brief }}", nil
		}),
		"second": testProvider(func(_ context.Context, prompt string) (string, error) {
			secondCalls++
			if prompt != "Use: outline {{ input.brief }}" {
				return "", errors.New("prior output was not passed literally")
			}
			if secondCalls == 1 {
				return "", errors.New("temporary failure")
			}
			return "final script", nil
		}),
	})
	definitions, err := yaml.Load(fstest.MapFS{
		"example.yaml": {Data: []byte(`version: 1
id: sample
steps:
  - id: outline
    provider: first
    prompt: 'Brief: {{ input.brief }}'
  - id: script
    provider: second
    timeout: 1s
    prompt: 'Use: {{ steps.outline.output }}'
`)},
	})
	if err != nil {
		t.Fatal(err)
	}
	service, err := services.NewRunService(runner, repository.NewRunRepository(store.DB))
	if err != nil {
		t.Fatal(err)
	}
	defer service.Close()
	host := "127.0.0.1:7340"
	app := handler.New(service, definitions, host, false)
	request := func(method, path string, form url.Values, origin string) *httptest.ResponseRecorder {
		response := httptest.NewRecorder()
		req := httptest.NewRequest(method, "http://"+host+path, strings.NewReader(form.Encode()))
		req.Header.Set("Content-Type", "application/x-www-form-urlencoded")
		if origin != "" {
			req.Header.Set("Origin", origin)
		}
		app.ServeHTTP(response, req)
		return response
	}
	form := url.Values{"workflow": {"sample"}, "brief": {"test <script>"}}
	if res := request("POST", "/runs", form, "https://example.org"); res.Code != http.StatusForbidden {
		t.Fatalf("cross-origin POST returned %d", res.Code)
	}
	start := request("POST", "/runs", form, "http://"+host)
	if start.Code != http.StatusSeeOther {
		t.Fatalf("start returned %d: %s", start.Code, start.Body)
	}
	path := start.Header().Get("Location")
	id := strings.TrimPrefix(path, "/runs/")
	failed := waitState(t, service, id, entity.Failed)
	if len(failed.Attempts) != 2 || failed.Attempts[1].Error != "temporary failure" {
		t.Fatalf("unexpected fail state: %+v", failed.Attempts)
	}
	detail := request("GET", path, nil, "")
	if detail.Code != http.StatusOK || !strings.Contains(detail.Body.String(), "test &lt;script&gt;") {
		t.Fatalf("detail returned %d: %s", detail.Code, detail.Body)
	}
	definitions["sample"] = entity.Definition{}
	if res := request("POST", path+"/retry", nil, "http://"+host); res.Code != http.StatusSeeOther {
		t.Fatalf("retry returned %d: %s", res.Code, res.Body)
	}
	completed := waitState(t, service, id, entity.Succeeded)
	if err := service.Close(); err != nil {
		t.Fatal(err)
	}
	if len(completed.Attempts) != 3 || firstCalls != 1 || secondCalls != 2 {
		t.Fatalf("retry reran the wrong steps: %+v, calls %d/%d", completed.Attempts, firstCalls, secondCalls)
	}
	export := request("GET", path+"/export", nil, "")
	if export.Code != http.StatusOK || !strings.Contains(export.Body.String(), "## outline") || !strings.Contains(export.Body.String(), "final script") {
		t.Fatalf("export returned %d: %s", export.Code, export.Body)
	}
}

func TestWorkflowCancelTimeoutAndRecovery(t *testing.T) {
	database := filepath.Join(t.TempDir(), "runs.db")
	store, err := database_provider.NewSQLiteClient(database)
	if err != nil {
		t.Fatal(err)
	}
	defer func() { store.Close() }()
	began := make(chan struct{}, 1)
	runner := services.NewRunner(map[string]ports.Provider{
		"block": testProvider(func(ctx context.Context, _ string) (string, error) {
			began <- struct{}{}
			<-ctx.Done()
			return "", ctx.Err()
		}),
	})
	service, err := services.NewRunService(runner, repository.NewRunRepository(store.DB))
	if err != nil {
		t.Fatal(err)
	}
	defer service.Close()
	definition := entity.Definition{ID: "work", Version: 1, Steps: []entity.Step{
		{ID: "step", Provider: "block", Prompt: "{{ input.brief }}"},
	}}
	id, err := service.Start(definition, "brief")
	if err != nil {
		t.Fatal(err)
	}
	select {
	case <-began:
	case <-time.After(time.Second):
		t.Fatal("provider did not start")
	}
	if _, err := service.Start(definition, "other"); !errors.Is(err, entity.ErrBusy) {
		t.Fatalf("concurrent start returned %v", err)
	}
	if err := service.Cancel(id); err != nil {
		t.Fatal(err)
	}
	waitState(t, service, id, entity.Canceled)

	definition.Steps[0].Timeout = "10ms"
	timed, err := service.Start(definition, "brief")
	if err != nil {
		t.Fatal(err)
	}
	if attempt := waitState(t, service, timed, entity.Failed).Attempts[0]; !strings.Contains(attempt.Error, "deadline exceeded") {
		t.Fatalf("unexpected timeout result: %+v", attempt)
	}
	if err := service.Close(); err != nil {
		t.Fatal(err)
	}

	// Persist the state a crash leaves behind, then reopen the database.
	stranded := entity.Run{ID: "stranded", Definition: definition, Brief: "original", State: entity.Running,
		Created: time.Now(), Attempts: []entity.Attempt{{Step: 0, State: entity.Running}}}
	if err := repository.NewRunRepository(store.DB).Save(stranded); err != nil {
		t.Fatal(err)
	}
	if err := store.Close(); err != nil {
		t.Fatal(err)
	}
	store, err = database_provider.NewSQLiteClient(database)
	if err != nil {
		t.Fatal(err)
	}
	recovery := services.NewRunner(map[string]ports.Provider{
		"block": testProvider(func(_ context.Context, prompt string) (string, error) {
			return prompt, nil
		}),
	})
	restarted, err := services.NewRunService(recovery, repository.NewRunRepository(store.DB))
	if err != nil {
		t.Fatal(err)
	}
	defer restarted.Close()
	interrupted := waitState(t, restarted, stranded.ID, entity.Interrupted)
	if interrupted.Attempts[0].State != entity.Interrupted {
		t.Fatal("active attempt was not marked interrupted")
	}
	if err := restarted.Retry(stranded.ID); err != nil {
		t.Fatal(err)
	}
	result := waitState(t, restarted, stranded.ID, entity.Succeeded)
	if len(result.Attempts) != 2 || result.Attempts[1].Output != "original" {
		t.Fatalf("unexpected resumed attempts: %+v", result.Attempts)
	}
}

func waitState(t *testing.T, service ports.RunService, id string, state entity.State) entity.Run {
	t.Helper()
	deadline := time.Now().Add(3 * time.Second)
	for {
		run, err := service.Get(id)
		if err != nil {
			t.Fatal(err)
		}
		if run.State == state {
			return run
		}
		if time.Now().After(deadline) {
			t.Fatalf("run state = %s, want %s. Attempts: %+v", run.State, state, run.Attempts)
		}
		time.Sleep(5 * time.Millisecond)
	}
}
