package application_test

import (
	"context"
	"crypto/rand"
	"database/sql"
	"encoding/hex"
	"encoding/json"
	"errors"
	"net/http"
	"net/http/httptest"
	"os"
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

// testDatabase returns a Postgres URL and a fresh schema that is dropped when
// the test ends. It reads TEST_DATABASE_URL, then DATABASE_URL, and skips the
// test when no database is reachable.
func testDatabase(t *testing.T) (string, string) {
	t.Helper()
	dsn := os.Getenv("TEST_DATABASE_URL")
	if dsn == "" {
		dsn = os.Getenv("DATABASE_URL")
	}
	if dsn == "" {
		dsn = "postgres://localhost:5432/ai_workflow_runner?sslmode=disable"
	}
	db, err := sql.Open("pgx", dsn)
	if err != nil {
		t.Fatal(err)
	}
	if err := db.Ping(); err != nil {
		db.Close()
		t.Skipf("Postgres not available at TEST_DATABASE_URL/DATABASE_URL: %v", err)
	}
	var suffix [6]byte
	if _, err := rand.Read(suffix[:]); err != nil {
		t.Fatal(err)
	}
	schema := "test_" + hex.EncodeToString(suffix[:])
	t.Cleanup(func() {
		if _, err := db.Exec("DROP SCHEMA IF EXISTS " + schema + " CASCADE"); err != nil {
			t.Error(err)
		}
		db.Close()
	})
	return dsn, schema
}

type testProvider func(context.Context, string) (string, error)

func (f testProvider) Generate(ctx context.Context, prompt string) (string, error) {
	return f(ctx, prompt)
}

func TestWorkflowRetryAndExport(t *testing.T) {
	dsn, schema := testDatabase(t)
	store, err := database_provider.NewPostgresClient(context.Background(), dsn, schema)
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
	app := handler.New(host, handler.Options{Runs: service, Definitions: definitions})
	request := func(method, path, body, origin string) *httptest.ResponseRecorder {
		response := httptest.NewRecorder()
		req := httptest.NewRequest(method, "http://"+host+path, strings.NewReader(body))
		if body != "" {
			req.Header.Set("Content-Type", "application/json")
		}
		if origin != "" {
			req.Header.Set("Origin", origin)
		}
		app.ServeHTTP(response, req)
		return response
	}
	body := `{"workflow": "sample", "inputs": {"brief": "test <script>"}}`
	if res := request("POST", "/api/runs", body, "https://example.org"); res.Code != http.StatusForbidden {
		t.Fatalf("cross-origin POST returned %d", res.Code)
	}
	start := request("POST", "/api/runs", body, "http://"+host)
	if start.Code != http.StatusCreated {
		t.Fatalf("start returned %d: %s", start.Code, start.Body)
	}
	var started struct{ ID string }
	if err := json.Unmarshal(start.Body.Bytes(), &started); err != nil || started.ID == "" {
		t.Fatalf("start returned %s: %v", start.Body, err)
	}
	id := started.ID
	path := "/api/runs/" + id
	failed := waitState(t, service, id, entity.Failed)
	if len(failed.Attempts) != 2 || failed.Attempts[1].Error != "temporary failure" {
		t.Fatalf("unexpected fail state: %+v", failed.Attempts)
	}
	detail := request("GET", path, "", "")
	var run struct {
		Brief    string
		State    string
		Attempts []struct{ Error string }
	}
	if err := json.Unmarshal(detail.Body.Bytes(), &run); detail.Code != http.StatusOK || err != nil ||
		run.Brief != "test <script>" || run.State != "failed" || len(run.Attempts) != 2 {
		t.Fatalf("detail returned %d: %s", detail.Code, detail.Body)
	}
	if res := request("GET", "/api/runs/missing", "", ""); res.Code != http.StatusNotFound || !strings.Contains(res.Body.String(), `"error"`) {
		t.Fatalf("missing run returned %d: %s", res.Code, res.Body)
	}
	definitions["sample"] = entity.Definition{}
	if res := request("POST", path+"/retry", "", "http://"+host); res.Code != http.StatusNoContent {
		t.Fatalf("retry returned %d: %s", res.Code, res.Body)
	}
	completed := waitState(t, service, id, entity.Succeeded)
	if err := service.Close(); err != nil {
		t.Fatal(err)
	}
	if len(completed.Attempts) != 3 || firstCalls != 1 || secondCalls != 2 {
		t.Fatalf("retry reran the wrong steps: %+v, calls %d/%d", completed.Attempts, firstCalls, secondCalls)
	}
	export := request("GET", path+"/export", "", "")
	if export.Code != http.StatusOK || !strings.Contains(export.Body.String(), "## outline") || !strings.Contains(export.Body.String(), "final script") {
		t.Fatalf("export returned %d: %s", export.Code, export.Body)
	}
}

func TestWorkflowCancelTimeoutAndRecovery(t *testing.T) {
	dsn, schema := testDatabase(t)
	store, err := database_provider.NewPostgresClient(context.Background(), dsn, schema)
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
	store, err = database_provider.NewPostgresClient(context.Background(), dsn, schema)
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

func TestChatAPI(t *testing.T) {
	dsn, schema := testDatabase(t)
	store, err := database_provider.NewPostgresClient(context.Background(), dsn, schema)
	if err != nil {
		t.Fatal(err)
	}
	defer store.Close()
	runner := services.NewRunner(map[string]ports.Provider{
		"echo": testProvider(func(_ context.Context, prompt string) (string, error) {
			return "echo: " + prompt[len(prompt)-min(len(prompt), 20):], nil
		}),
	})
	chats, err := services.NewChatService(runner, repository.NewChatRepository(store.DB))
	if err != nil {
		t.Fatal(err)
	}
	defer chats.Close()
	host := "127.0.0.1:7340"
	app := handler.New(host, handler.Options{Chats: chats})
	call := func(method, path, body string) *httptest.ResponseRecorder {
		response := httptest.NewRecorder()
		req := httptest.NewRequest(method, "http://"+host+path, strings.NewReader(body))
		if body != "" {
			req.Header.Set("Content-Type", "application/json")
		}
		req.Header.Set("Origin", "http://"+host)
		app.ServeHTTP(response, req)
		return response
	}
	type chatResponse struct {
		ID, Title, Provider string
		Pending             bool
		Messages            []struct{ Role, Content, State string }
	}
	wait := func(id string) chatResponse {
		t.Helper()
		deadline := time.Now().Add(3 * time.Second)
		for {
			var chat chatResponse
			res := call("GET", "/api/chats/"+id, "")
			if err := json.Unmarshal(res.Body.Bytes(), &chat); res.Code != http.StatusOK || err != nil {
				t.Fatalf("get chat returned %d: %s", res.Code, res.Body)
			}
			if !chat.Pending {
				return chat
			}
			if time.Now().After(deadline) {
				t.Fatal("reply still pending")
			}
			time.Sleep(5 * time.Millisecond)
		}
	}

	if res := call("GET", "/api/info", ""); !strings.Contains(res.Body.String(), `"providers":["echo"]`) {
		t.Fatalf("info returned %s", res.Body)
	}
	if res := call("POST", "/api/chats", `{"provider": "nope", "content": "hi"}`); res.Code != http.StatusBadRequest {
		t.Fatalf("unknown provider returned %d: %s", res.Code, res.Body)
	}
	res := call("POST", "/api/chats", `{"provider": "echo", "content": "hello there"}`)
	var created struct{ ID string }
	if err := json.Unmarshal(res.Body.Bytes(), &created); res.Code != http.StatusCreated || err != nil {
		t.Fatalf("create returned %d: %s", res.Code, res.Body)
	}
	chat := wait(created.ID)
	if chat.Title != "hello there" || len(chat.Messages) != 2 || chat.Messages[1].Content != "echo: hello there" {
		t.Fatalf("first reply: %+v", chat)
	}
	if res := call("POST", "/api/chats/"+created.ID+"/messages", `{"content": "and again"}`); res.Code != http.StatusAccepted {
		t.Fatalf("send returned %d: %s", res.Code, res.Body)
	}
	chat = wait(created.ID)
	if len(chat.Messages) != 4 || chat.Messages[3].State != "succeeded" || !strings.HasPrefix(chat.Messages[3].Content, "echo: ") {
		t.Fatalf("second reply: %+v", chat.Messages)
	}
	if res := call("POST", "/api/chats/"+created.ID+"/cancel", ""); res.Code != http.StatusConflict {
		t.Fatalf("cancel with nothing pending returned %d", res.Code)
	}
	if res := call("GET", "/api/chats/missing", ""); res.Code != http.StatusNotFound {
		t.Fatalf("missing chat returned %d", res.Code)
	}
	var list []struct{ ID string }
	if err := json.Unmarshal(call("GET", "/api/chats", "").Body.Bytes(), &list); err != nil || len(list) != 1 || list[0].ID != created.ID {
		t.Fatalf("list returned %+v, %v", list, err)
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
