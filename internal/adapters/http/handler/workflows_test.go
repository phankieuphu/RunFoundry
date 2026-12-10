package handler_test

import (
	"net/http"
	"net/http/httptest"
	"os"
	"strings"
	"testing"

	"ai-workflow-runner/internal/adapters/http/handler"
	"ai-workflow-runner/internal/adapters/yaml"
	"ai-workflow-runner/internal/domain/entity"
	"ai-workflow-runner/internal/domain/ports"
)

type workflowTestRuns struct{ ports.RunService }

func (workflowTestRuns) Validate(entity.Definition) error { return nil }

func TestCreatedWorkflowIsAvailableAndPersists(t *testing.T) {
	directory := t.TempDir()
	options := handler.Options{
		Runs: workflowTestRuns{},
		SaveWorkflow: func(definition entity.Definition) error {
			return yaml.Save(directory, definition)
		},
	}
	const host = "localhost:7340"
	const body = `{"id":"example","version":1,"steps":[{"id":"draft","provider":"codex","prompt":"Draft {{ input.brief }}"}]}`
	app := handler.New(host, options)
	request := func(method, path, body string, status int) string {
		t.Helper()
		req := httptest.NewRequest(method, "http://"+host+path, strings.NewReader(body))
		req.Header.Set("Content-Type", "application/json")
		response := httptest.NewRecorder()
		app.ServeHTTP(response, req)
		if response.Code != status {
			t.Fatalf("%s %s returned %d, want %d: %s", method, path, response.Code, status, response.Body)
		}
		return response.Body.String()
	}
	request(http.MethodPost, "/api/workflows", body, http.StatusCreated)
	request(http.MethodGet, "/api/workflows/example", "", http.StatusOK)
	request(http.MethodPost, "/api/workflows", body, http.StatusConflict)

	definitions, err := yaml.Load(os.DirFS(directory))
	if err != nil {
		t.Fatal(err)
	}
	definition := definitions["example"]
	if len(definition.Steps) != 1 || definition.Steps[0].Prompt != "Draft {{ input.brief }}" {
		t.Fatalf("unexpected saved definition: %+v", definition)
	}
	options.Definitions = definitions
	app = handler.New(host, options)
	request(http.MethodGet, "/api/workflows/example", "", http.StatusOK)
}
