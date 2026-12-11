package handler

import (
	"context"
	"encoding/json"
	"net/http"
	"net/http/httptest"
	"strings"
	"testing"

	"ai-workflow-runner/internal/domain/entity"
	"ai-workflow-runner/internal/domain/ports"
)

type draftTestChat struct{ ports.ChatService }

func (draftTestChat) Providers() []string { return []string{"codex"} }

func (draftTestChat) RecordExchange(id, provider, content, reply string) (string, error) {
	return "draft-chat", nil
}

type draftTestRuns struct{ ports.RunService }

func (draftTestRuns) Validate(entity.Definition) error { return nil }

type draftTestWorkflows struct{ ports.WorkflowService }

func (draftTestWorkflows) List() []entity.Definition {
	return []entity.Definition{{Version: 1, ID: "saved-review", Steps: []entity.Step{{ID: "read"}, {ID: "judge"}}}}
}

func TestDraftWorkflowReturnsUnsavedSteps(t *testing.T) {
	const host = "localhost:7340"
	app := New(host, Options{
		Runs: draftTestRuns{}, Chats: draftTestChat{}, Workflows: draftTestWorkflows{}, Live: true,
		DraftAgent: func(_ context.Context, provider, prompt string) (string, error) {
			if provider != "codex" || !strings.Contains(prompt, "summarize reports") || !strings.Contains(prompt, "existing-workflow") ||
				!strings.Contains(prompt, "- saved-review (steps: read, judge)") {
				t.Fatalf("unexpected drafting request for %q", provider)
			}
			return "```yaml\nversion: 1\nid: report-summary\nsteps:\n  - id: summarize\n    provider: codex\n    prompt: 'Summarize {{ input.brief }}'\n```", nil
		},
	})
	request := httptest.NewRequest(http.MethodPost, "http://"+host+"/api/workflows/draft",
		strings.NewReader(`{"description":"summarize reports","provider":"codex","currentYaml":"id: existing-workflow"}`))
	request.Header.Set("Content-Type", "application/json")
	response := httptest.NewRecorder()
	app.ServeHTTP(response, request)
	if response.Code != http.StatusOK {
		t.Fatalf("draft returned %d: %s", response.Code, response.Body)
	}
	var draft struct {
		ChatID string
		ID     string
		Steps  []struct{ Prompt string }
	}
	if err := json.Unmarshal(response.Body.Bytes(), &draft); err != nil {
		t.Fatal(err)
	}
	if draft.ChatID != "draft-chat" || draft.ID != "report-summary" || len(draft.Steps) != 1 || draft.Steps[0].Prompt != "Summarize {{ input.brief }}" {
		t.Fatalf("unexpected draft: %+v", draft)
	}
}
