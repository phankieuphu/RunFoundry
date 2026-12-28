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
	"sync"
	"sync/atomic"
	"testing"
	"testing/fstest"
	"time"

	database_provider "runfoundry/internal/adapters/database/provider"
	"runfoundry/internal/adapters/http/handler"
	"runfoundry/internal/adapters/repository"
	"runfoundry/internal/adapters/yaml"
	"runfoundry/internal/domain/entity"
	"runfoundry/internal/domain/ports"
	"runfoundry/internal/domain/services"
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
		dsn = "postgres://localhost:5432/runfoundry?sslmode=disable"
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
	workflowRepository := yaml.NewRepository(fstest.MapFS{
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
	}, t.TempDir())
	service, err := services.NewRunService(runner, repository.NewRunRepository(store.DB), nil)
	if err != nil {
		t.Fatal(err)
	}
	defer service.Close()
	workflowService, err := services.NewWorkflowService(workflowRepository, service.ValidateWith)
	if err != nil {
		t.Fatal(err)
	}
	host := "127.0.0.1:7340"
	app := handler.New(host, handler.Options{Runs: service, Workflows: workflowService})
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
	// Retry must use the run's stored copy, not the catalog's current version.
	changed := `{"yaml": "version: 1\nid: sample\nsteps:\n  - id: only\n    provider: first\n    prompt: changed\n"}`
	if res := request("PUT", "/api/workflows/sample/definition", changed, "http://"+host); res.Code != http.StatusOK {
		t.Fatalf("update returned %d: %s", res.Code, res.Body)
	}
	if res := request("DELETE", "/api/workflows/sample", "", "http://"+host); res.Code != http.StatusConflict {
		t.Fatalf("deleting a bundled workflow returned %d: %s", res.Code, res.Body)
	}
	created := `{"yaml": "version: 1\nid: extra\nsteps:\n  - id: only\n    provider: first\n    prompt: hi\n"}`
	if res := request("POST", "/api/workflows", created, "http://"+host); res.Code != http.StatusCreated {
		t.Fatalf("create returned %d: %s", res.Code, res.Body)
	}
	if res := request("POST", "/api/workflows", created, "http://"+host); res.Code != http.StatusConflict {
		t.Fatalf("duplicate create returned %d: %s", res.Code, res.Body)
	}
	if res := request("DELETE", "/api/workflows/extra", "", "http://"+host); res.Code != http.StatusNoContent {
		t.Fatalf("delete returned %d: %s", res.Code, res.Body)
	}
	if res := request("GET", "/api/workflows/extra", "", ""); res.Code != http.StatusNotFound {
		t.Fatalf("deleted workflow returned %d: %s", res.Code, res.Body)
	}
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
	service, err := services.NewRunService(runner, repository.NewRunRepository(store.DB), nil)
	if err != nil {
		t.Fatal(err)
	}
	defer service.Close()
	definition := entity.Definition{ID: "work", Version: 1, Steps: []entity.Step{
		{ID: "step", Provider: "block", Prompt: "{{ input.brief }}"},
	}}
	id, err := service.Start(definition, "brief", "")
	if err != nil {
		t.Fatal(err)
	}
	select {
	case <-began:
	case <-time.After(time.Second):
		t.Fatal("provider did not start")
	}
	other, err := service.Start(definition, "other", "")
	if err != nil {
		t.Fatalf("concurrent start returned %v", err)
	}
	select {
	case <-began:
	case <-time.After(time.Second):
		t.Fatal("second provider did not start concurrently")
	}
	if err := service.Cancel(id); err != nil {
		t.Fatal(err)
	}
	waitState(t, service, id, entity.Canceled)
	if run, err := service.Get(other); err != nil || run.State != entity.Running {
		t.Fatalf("second run affected by cancel of first: run=%+v err=%v", run, err)
	}
	if err := service.Cancel(other); err != nil {
		t.Fatal(err)
	}
	waitState(t, service, other, entity.Canceled)

	definition.Steps[0].Timeout = "10ms"
	timed, err := service.Start(definition, "brief", "")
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
	restarted, err := services.NewRunService(recovery, repository.NewRunRepository(store.DB), nil)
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

type streamingTestProvider func(context.Context, string, func(string)) (string, error)

func (f streamingTestProvider) Generate(ctx context.Context, prompt string) (string, error) {
	return f(ctx, prompt, func(string) {})
}

func (f streamingTestProvider) GenerateStream(ctx context.Context, prompt string, onText func(string)) (string, error) {
	return f(ctx, prompt, onText)
}

// TestParallelAgentsAPI runs two agents side by side and a step combining
// them through the HTTP API and Postgres: each agent's attempt must be stored
// on its own, a failed agent blocks the combine step, and Continue can target
// the failed agent.
func TestParallelAgentsAPI(t *testing.T) {
	dsn, schema := testDatabase(t)
	store, err := database_provider.NewPostgresClient(context.Background(), dsn, schema)
	if err != nil {
		t.Fatal(err)
	}
	defer store.Close()
	var barrier sync.WaitGroup
	barrier.Add(2)
	var callsA, callsB int32
	runner := services.NewRunner(map[string]ports.Provider{
		"a": streamingTestProvider(func(_ context.Context, prompt string, onText func(string)) (string, error) {
			if atomic.AddInt32(&callsA, 1) == 1 {
				// Fail only after agent B has started too.
				barrier.Done()
				barrier.Wait()
				onText("A partial")
				return "", errors.New("connection reset")
			}
			onText(" and the rest")
			return " and the rest", nil
		}),
		"b": streamingTestProvider(func(_ context.Context, _ string, onText func(string)) (string, error) {
			atomic.AddInt32(&callsB, 1)
			barrier.Done()
			barrier.Wait()
			onText("B answer")
			return "B answer", nil
		}),
		"c": testProvider(func(_ context.Context, prompt string) (string, error) { return "combined: " + prompt, nil }),
	})
	workflowRepository := yaml.NewRepository(fstest.MapFS{}, t.TempDir())
	runs := repository.NewRunRepository(store.DB)
	service, err := services.NewRunService(runner, runs, nil)
	if err != nil {
		t.Fatal(err)
	}
	defer service.Close()
	workflowService, err := services.NewWorkflowService(workflowRepository, service.ValidateWith)
	if err != nil {
		t.Fatal(err)
	}
	host := "127.0.0.1:7340"
	app := handler.New(host, handler.Options{Runs: service, Workflows: workflowService})
	request := func(method, path, body string) *httptest.ResponseRecorder {
		response := httptest.NewRecorder()
		req := httptest.NewRequest(method, "http://"+host+path, strings.NewReader(body))
		if body != "" {
			req.Header.Set("Content-Type", "application/json")
		}
		req.Header.Set("Origin", "http://"+host)
		app.ServeHTTP(response, req)
		return response
	}

	workflow := `version: 1
id: panel
steps:
  - id: agent-a
    provider: a
    prompt: "A: {{ input.brief }}"
    needs: []
  - id: agent-b
    provider: b
    prompt: "B: {{ input.brief }}"
    needs: []
  - id: combine
    provider: c
    prompt: "{{ steps.agent-a.output }} | {{ steps.agent-b.output }}"
    needs: [agent-a, agent-b]
`
	body, _ := json.Marshal(map[string]string{"yaml": workflow})
	if res := request("POST", "/api/workflows", string(body)); res.Code != http.StatusCreated {
		t.Fatalf("create returned %d: %s", res.Code, res.Body)
	}
	// The saved file keeps needs: [] distinct from an omitted needs.
	definition := request("GET", "/api/workflows/panel/definition", "")
	if !strings.Contains(definition.Body.String(), `needs: []`) || !strings.Contains(definition.Body.String(), `needs: [agent-a, agent-b]`) {
		t.Fatalf("definition lost needs: %s", definition.Body)
	}

	start := request("POST", "/api/runs", `{"workflow": "panel", "inputs": {"brief": "q"}}`)
	var started struct{ ID string }
	if err := json.Unmarshal(start.Body.Bytes(), &started); start.Code != http.StatusCreated || err != nil {
		t.Fatalf("start returned %d: %s", start.Code, start.Body)
	}
	id := started.ID
	waitState(t, service, id, entity.Failed)

	// Read straight from Postgres: both concurrently finished attempts are stored.
	stored, err := runs.Get(id)
	if err != nil {
		t.Fatal(err)
	}
	if len(stored.Attempts) != 2 {
		t.Fatalf("stored attempts = %+v", stored.Attempts)
	}
	for _, attempt := range stored.Attempts {
		want := map[int]entity.Attempt{
			0: {State: entity.Failed, Output: "A partial"},
			1: {State: entity.Succeeded, Output: "B answer"},
		}[attempt.Step]
		if attempt.State != want.State || attempt.Output != want.Output {
			t.Fatalf("step %d stored as %s %q", attempt.Step, attempt.State, attempt.Output)
		}
	}

	var run struct {
		Steps []struct {
			ID    string
			Needs []string
		}
		Blocked     []string
		Continuable []string
	}
	detail := request("GET", "/api/runs/"+id, "")
	if err := json.Unmarshal(detail.Body.Bytes(), &run); err != nil {
		t.Fatal(err)
	}
	if len(run.Steps) != 3 || len(run.Steps[0].Needs) != 0 || strings.Join(run.Steps[2].Needs, ",") != "agent-a,agent-b" {
		t.Fatalf("steps = %+v", run.Steps)
	}
	if strings.Join(run.Blocked, ",") != "combine" || strings.Join(run.Continuable, ",") != "agent-a" {
		t.Fatalf("blocked = %v, continuable = %v", run.Blocked, run.Continuable)
	}

	if res := request("POST", "/api/runs/"+id+"/continue?step=agent-b", ""); res.Code != http.StatusConflict {
		t.Fatalf("continuing a finished agent returned %d: %s", res.Code, res.Body)
	}
	if res := request("POST", "/api/runs/"+id+"/continue?step=agent-a", ""); res.Code != http.StatusNoContent {
		t.Fatalf("continue returned %d: %s", res.Code, res.Body)
	}
	done := waitState(t, service, id, entity.Succeeded)
	if atomic.LoadInt32(&callsB) != 1 {
		t.Fatalf("agent B ran %d times; its output should be reused", callsB)
	}
	last := done.Attempts[len(done.Attempts)-1]
	if last.Output != "combined: A partial and the rest | B answer" {
		t.Fatalf("combine output = %q", last.Output)
	}

	// A crash with both agents running leaves both attempts interrupted.
	if err := service.Close(); err != nil {
		t.Fatal(err)
	}
	panel, err := workflowService.Get("panel")
	if err != nil {
		t.Fatal(err)
	}
	stranded := entity.Run{ID: "stranded-panel", Definition: panel, Brief: "q", State: entity.Running, Created: time.Now(),
		Attempts: []entity.Attempt{{Step: 0, State: entity.Running, Output: "a so far"}, {Step: 1, State: entity.Running}}}
	if err := runs.Save(stranded); err != nil {
		t.Fatal(err)
	}
	restarted, err := services.NewRunService(runner, runs, nil)
	if err != nil {
		t.Fatal(err)
	}
	defer restarted.Close()
	recovered, err := restarted.Get(stranded.ID)
	if err != nil {
		t.Fatal(err)
	}
	if recovered.State != entity.Interrupted || recovered.Attempts[0].State != entity.Interrupted ||
		recovered.Attempts[1].State != entity.Interrupted || recovered.Attempts[0].Output != "a so far" {
		t.Fatalf("recovery left %+v", recovered)
	}
}

// TestWorkspaceAPI starts a run in a chosen folder through the HTTP API, checks
// it is stored in Postgres and shown with the run, lists folders for the
// picker, and refuses a retry once the folder is gone.
func TestWorkspaceAPI(t *testing.T) {
	dsn, schema := testDatabase(t)
	store, err := database_provider.NewPostgresClient(context.Background(), dsn, schema)
	if err != nil {
		t.Fatal(err)
	}
	defer store.Close()
	var calls int32
	runner := services.NewRunner(map[string]ports.Provider{
		"reader": testProvider(func(ctx context.Context, _ string) (string, error) {
			if atomic.AddInt32(&calls, 1) == 1 {
				return "", errors.New("temporary failure")
			}
			data, err := os.ReadFile(ports.WorkDir(ctx) + "/notes.txt")
			return string(data), err
		}),
	})
	runs := repository.NewRunRepository(store.DB)
	service, err := services.NewRunService(runner, runs, nil)
	if err != nil {
		t.Fatal(err)
	}
	defer service.Close()
	workflowService, err := services.NewWorkflowService(yaml.NewRepository(fstest.MapFS{
		"w.yaml": {Data: []byte("version: 1\nid: w\nsteps:\n  - id: read\n    provider: reader\n    prompt: go\n")},
	}, t.TempDir()), service.ValidateWith)
	if err != nil {
		t.Fatal(err)
	}
	host := "127.0.0.1:7340"
	app := handler.New(host, handler.Options{Runs: service, Workflows: workflowService})
	request := func(method, path, body string) *httptest.ResponseRecorder {
		response := httptest.NewRecorder()
		req := httptest.NewRequest(method, "http://"+host+path, strings.NewReader(body))
		if body != "" {
			req.Header.Set("Content-Type", "application/json")
		}
		req.Header.Set("Origin", "http://"+host)
		app.ServeHTTP(response, req)
		return response
	}

	root := t.TempDir()
	workspace := root + "/project"
	for _, dir := range []string{workspace, root + "/.hidden"} {
		if err := os.Mkdir(dir, 0700); err != nil {
			t.Fatal(err)
		}
	}
	if err := os.WriteFile(workspace+"/notes.txt", []byte("known file"), 0600); err != nil {
		t.Fatal(err)
	}

	// The picker lists folders only, without hidden ones.
	listing := request("GET", "/api/folders?path="+root, "")
	var folders struct {
		Path, Parent string
		Folders      []struct{ Name, Path string }
	}
	if err := json.Unmarshal(listing.Body.Bytes(), &folders); listing.Code != http.StatusOK || err != nil ||
		folders.Path != root || folders.Parent == "" || len(folders.Folders) != 1 || folders.Folders[0].Path != workspace {
		t.Fatalf("folders returned %d: %s", listing.Code, listing.Body)
	}
	if res := request("GET", "/api/folders?path="+workspace+"/notes.txt", ""); res.Code != http.StatusBadRequest {
		t.Fatalf("listing a file returned %d: %s", res.Code, res.Body)
	}
	if res := request("GET", "/api/folders?path="+root+"/missing", ""); res.Code != http.StatusNotFound {
		t.Fatalf("listing a missing folder returned %d: %s", res.Code, res.Body)
	}

	if res := request("POST", "/api/runs", `{"workflow": "w", "inputs": {"brief": "b"}, "workspace": "`+root+`/missing"}`); res.Code != http.StatusBadRequest ||
		!strings.Contains(res.Body.String(), "does not exist") {
		t.Fatalf("start in a missing folder returned %d: %s", res.Code, res.Body)
	}
	start := request("POST", "/api/runs", `{"workflow": "w", "inputs": {"brief": "b"}, "workspace": "`+workspace+`"}`)
	var started struct{ ID string }
	if err := json.Unmarshal(start.Body.Bytes(), &started); start.Code != http.StatusCreated || err != nil {
		t.Fatalf("start returned %d: %s", start.Code, start.Body)
	}
	waitState(t, service, started.ID, entity.Failed)
	if stored, err := runs.Get(started.ID); err != nil || stored.Workspace != workspace {
		t.Fatalf("stored workspace %q, %v", stored.Workspace, err)
	}
	var run struct{ Workspace string }
	if err := json.Unmarshal(request("GET", "/api/runs/"+started.ID, "").Body.Bytes(), &run); err != nil || run.Workspace != workspace {
		t.Fatalf("run JSON workspace %q, %v", run.Workspace, err)
	}

	// Retry reuses the folder and reads the file there.
	if res := request("POST", "/api/runs/"+started.ID+"/retry", ""); res.Code != http.StatusNoContent {
		t.Fatalf("retry returned %d: %s", res.Code, res.Body)
	}
	done := waitState(t, service, started.ID, entity.Succeeded)
	if last := done.Attempts[len(done.Attempts)-1]; last.Output != "known file" {
		t.Fatalf("retry output %q", last.Output)
	}

	// A failed run whose folder is gone cannot be retried somewhere else.
	atomic.StoreInt32(&calls, 0)
	again := request("POST", "/api/runs", `{"workflow": "w", "inputs": {"brief": "b"}, "workspace": "`+workspace+`"}`)
	if err := json.Unmarshal(again.Body.Bytes(), &started); err != nil {
		t.Fatal(err)
	}
	waitState(t, service, started.ID, entity.Failed)
	if err := os.RemoveAll(workspace); err != nil {
		t.Fatal(err)
	}
	if res := request("POST", "/api/runs/"+started.ID+"/retry", ""); res.Code != http.StatusConflict ||
		!strings.Contains(res.Body.String(), workspace) {
		t.Fatalf("retry without the folder returned %d: %s", res.Code, res.Body)
	}
}

// TestRunWorkflowAPI runs one saved workflow twice inside another, through
// HTTP and Postgres: both invocations share the run and its folder, a failure
// inside one is retried without redoing finished work, and the retry keeps the
// child workflow as it was when the run started.
func TestRunWorkflowAPI(t *testing.T) {
	dsn, schema := testDatabase(t)
	store, err := database_provider.NewPostgresClient(context.Background(), dsn, schema)
	if err != nil {
		t.Fatal(err)
	}
	defer store.Close()
	workspace := t.TempDir()
	if err := os.WriteFile(workspace+"/notes.txt", []byte("known file"), 0600); err != nil {
		t.Fatal(err)
	}
	var (
		mu       sync.Mutex
		prompts  []string
		dirs     []string
		failOnce = true
	)
	runner := services.NewRunner(map[string]ports.Provider{
		"reader": testProvider(func(ctx context.Context, prompt string) (string, error) {
			mu.Lock()
			defer mu.Unlock()
			prompts = append(prompts, prompt)
			dirs = append(dirs, ports.WorkDir(ctx))
			if failOnce && strings.Contains(prompt, "beta") {
				failOnce = false
				return "", errors.New("temporary failure")
			}
			data, err := os.ReadFile(ports.WorkDir(ctx) + "/notes.txt")
			return "<" + prompt + " | " + string(data) + ">", err
		}),
	})
	runs := repository.NewRunRepository(store.DB)
	var workflowService *services.WorkflowService
	service, err := services.NewRunService(runner, runs, nil,
		services.WithWorkflows(func(id string) (entity.Definition, bool) { return workflowService.Lookup(id) }))
	if err != nil {
		t.Fatal(err)
	}
	defer service.Close()
	workflowService, err = services.NewWorkflowService(yaml.NewRepository(fstest.MapFS{}, t.TempDir()), service.ValidateWith)
	if err != nil {
		t.Fatal(err)
	}
	host := "127.0.0.1:7340"
	app := handler.New(host, handler.Options{Runs: service, Workflows: workflowService})
	request := func(method, path, body string) *httptest.ResponseRecorder {
		response := httptest.NewRecorder()
		req := httptest.NewRequest(method, "http://"+host+path, strings.NewReader(body))
		if body != "" {
			req.Header.Set("Content-Type", "application/json")
		}
		req.Header.Set("Origin", "http://"+host)
		app.ServeHTTP(response, req)
		return response
	}
	saveYAML := func(method, path, yaml string) {
		t.Helper()
		body, _ := json.Marshal(map[string]string{"yaml": yaml})
		if res := request(method, path, string(body)); res.Code != http.StatusCreated && res.Code != http.StatusOK {
			t.Fatalf("%s %s returned %d: %s", method, path, res.Code, res.Body)
		}
	}
	child := func(verb string) string {
		return "version: 1\nid: summarize\nsteps:\n" +
			"  - id: read\n    provider: reader\n    prompt: \"read for {{ input.brief }}\"\n" +
			"  - id: write\n    provider: reader\n    prompt: \"" + verb + " {{ steps.read.output }}\"\n"
	}
	saveYAML("POST", "/api/workflows", child("summarize"))
	// The parent refers to a workflow that does not exist: the path names the step.
	missing := `{"yaml": "version: 1\nid: broken\nsteps:\n  - id: s\n    uses: nope\n"}`
	if res := request("POST", "/api/workflows", missing); res.Code != http.StatusBadRequest ||
		!strings.Contains(res.Body.String(), `in broken, step \"s\" runs workflow \"nope\"`) {
		t.Fatalf("missing workflow returned %d: %s", res.Code, res.Body)
	}
	saveYAML("POST", "/api/workflows", "version: 1\nid: parent\nsteps:\n"+
		"  - id: a\n    uses: summarize\n    with: {brief: alpha}\n    needs: []\n"+
		"  - id: b\n    uses: summarize\n    with: {brief: \"beta, not {{ input.brief }}\"}\n    needs: []\n"+
		"  - id: combine\n    provider: reader\n    prompt: \"combine {{ steps.a.output }} AND {{ steps.b.output }}\"\n    needs: [a, b]\n")
	// The definition lists the expanded steps a run will execute.
	var parent struct {
		RunSteps []struct{ ID, Group string }
	}
	if err := json.Unmarshal(request("GET", "/api/workflows/parent", "").Body.Bytes(), &parent); err != nil || len(parent.RunSteps) != 7 {
		t.Fatalf("runSteps = %+v, %v", parent.RunSteps, err)
	}

	start := request("POST", "/api/runs", `{"workflow": "parent", "inputs": {"brief": "topic"}, "workspace": "`+workspace+`"}`)
	var started struct{ ID string }
	if err := json.Unmarshal(start.Body.Bytes(), &started); start.Code != http.StatusCreated || err != nil {
		t.Fatalf("start returned %d: %s", start.Code, start.Body)
	}
	waitState(t, service, started.ID, entity.Failed)
	type runView struct {
		Workspace string
		Steps     []struct{ ID, Group, Uses string }
		Attempts  []struct {
			Step          int
			State, Output string
		}
		Blocked []string
	}
	var failed runView
	if err := json.Unmarshal(request("GET", "/api/runs/"+started.ID, "").Body.Bytes(), &failed); err != nil {
		t.Fatal(err)
	}
	var ids []string
	for _, step := range failed.Steps {
		ids = append(ids, step.ID+"@"+step.Group)
	}
	if got := strings.Join(ids, ","); got != "a/read@a,a/write@a,a@,b/read@b,b/write@b,b@,combine@" {
		t.Fatalf("run steps = %s", got)
	}
	// Invocation a finished; b failed inside, and what needs it is blocked.
	if got := strings.Join(failed.Blocked, ","); got != "b/write,b,combine" {
		t.Fatalf("blocked = %s", got)
	}
	if failed.Workspace != workspace {
		t.Fatalf("workspace = %q", failed.Workspace)
	}

	// Editing the child changes new runs, not the retry of this one.
	saveYAML("PUT", "/api/workflows/summarize/definition", child("REWRITTEN"))
	if res := request("POST", "/api/runs/"+started.ID+"/retry", ""); res.Code != http.StatusNoContent {
		t.Fatalf("retry returned %d: %s", res.Code, res.Body)
	}
	done := waitState(t, service, started.ID, entity.Succeeded)
	outputs := done.Outputs()
	if !strings.Contains(outputs["a/read"], "read for alpha | known file") || !strings.Contains(outputs["b/read"], "read for beta, not topic | known file") {
		t.Fatalf("child outputs: a=%q b=%q", outputs["a/read"], outputs["b/read"])
	}
	if outputs["a"] == outputs["b"] || !strings.HasPrefix(outputs["a"], "# summarize\n") {
		t.Fatalf("invocation results: a=%q b=%q", outputs["a"], outputs["b"])
	}
	if !strings.Contains(outputs["combine"], "alpha") || !strings.Contains(outputs["combine"], "beta") {
		t.Fatalf("combine = %q", outputs["combine"])
	}
	attempts := make(map[string]int)
	for _, attempt := range done.Attempts {
		attempts[done.Definition.Steps[attempt.Step].ID]++
	}
	if attempts["a/read"] != 1 || attempts["a/write"] != 1 || attempts["b/read"] != 2 {
		t.Fatalf("attempts per step = %v; the retry should redo only unfinished work", attempts)
	}
	mu.Lock()
	for i, prompt := range prompts {
		if strings.Contains(prompt, "REWRITTEN") {
			t.Fatalf("retry used the edited child workflow: %q", prompt)
		}
		if dirs[i] != workspace {
			t.Fatalf("prompt %q ran in %q, want %q", prompt, dirs[i], workspace)
		}
	}
	mu.Unlock()
	if _, err := os.Stat(workspace + "/notes.txt"); err != nil {
		t.Fatalf("workspace was not kept: %v", err)
	}

	// A new run uses the edited child.
	again := request("POST", "/api/runs", `{"workflow": "parent", "inputs": {"brief": "topic"}, "workspace": "`+workspace+`"}`)
	if err := json.Unmarshal(again.Body.Bytes(), &started); again.Code != http.StatusCreated || err != nil {
		t.Fatalf("second start returned %d: %s", again.Code, again.Body)
	}
	waitState(t, service, started.ID, entity.Succeeded)
	mu.Lock()
	defer mu.Unlock()
	rewritten := 0
	for _, prompt := range prompts {
		if strings.HasPrefix(prompt, "REWRITTEN") {
			rewritten++
		}
	}
	if rewritten != 2 {
		t.Fatalf("new run used the edited child in %d steps, want 2", rewritten)
	}
}
