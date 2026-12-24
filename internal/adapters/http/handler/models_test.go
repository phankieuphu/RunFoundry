package handler

import (
	"context"
	"net/http"
	"strings"
	"sync"
	"testing"
	"time"

	"runfoundry/internal/domain/entity"
	"runfoundry/internal/domain/ports"
	"runfoundry/internal/domain/services"
)

type preferenceStore struct {
	mu    sync.Mutex
	saved map[string]entity.ModelPreference
}

func (p *preferenceStore) ModelPreference(_ context.Context, principal string) (entity.ModelPreference, bool, error) {
	p.mu.Lock()
	defer p.mu.Unlock()
	pref, ok := p.saved[principal]
	return pref, ok, nil
}

func (p *preferenceStore) SetModelPreference(_ context.Context, principal, model string) (entity.ModelPreference, error) {
	p.mu.Lock()
	defer p.mu.Unlock()
	pref := entity.ModelPreference{PrincipalID: principal, ModelID: model, UpdatedAt: time.Date(2026, 12, 24, 8, 5, 0, 0, time.UTC)}
	p.saved[principal] = pref
	return pref, nil
}

func (p *preferenceStore) ClearModelPreference(_ context.Context, principal string) error {
	p.mu.Lock()
	defer p.mu.Unlock()
	delete(p.saved, principal)
	return nil
}

// modelStartRecorder records the run input of StartWith.
type modelStartRecorder struct {
	ports.RunService
	input entity.RunInput
	run   entity.Run
}

func (s *modelStartRecorder) StartWith(_ entity.Definition, input entity.RunInput) (string, error) {
	s.input = input
	return "run-1042", nil
}

func (s *modelStartRecorder) Get(string) (entity.Run, error) { return s.run, nil }

type modelWorkflow struct{ ports.WorkflowService }

func (modelWorkflow) Get(id string) (entity.Definition, error) {
	return entity.Definition{Version: 1, ID: id, Steps: []entity.Step{{ID: "planning", Provider: "claude", Prompt: "p"}}}, nil
}

func modelHandler(runs ports.RunService, token string) (http.Handler, *preferenceStore) {
	catalog := services.NewModelCatalog([]entity.AIModel{
		{ID: "claude:opus", Name: "Claude Opus", Provider: "claude", ProviderModel: "opus", IsDefault: true, Capabilities: []string{"run"}},
		{ID: "codex:default", Name: "Codex", Provider: "codex", Capabilities: []string{"run"}},
	}, func(context.Context) (map[string]bool, map[string]string) {
		return map[string]bool{"claude": true}, map[string]string{"codex": "Codex is signed out."}
	}, time.Hour)
	store := &preferenceStore{saved: make(map[string]entity.ModelPreference)}
	return signedIn(New("127.0.0.1:7340", Options{Runs: runs, Workflows: modelWorkflow{}, Models: catalog,
		Preferences: services.NewModelPreferenceService(catalog, store), AuthToken: token, LocalSessionKey: testSessionKey,
		Live: true, FullAccess: true})), store
}

func TestListModelsHidesProviderModel(t *testing.T) {
	h, _ := modelHandler(&modelStartRecorder{}, "")
	recorder, _ := doJSON(t, h, http.MethodGet, "/api/models", "")
	body := recorder.Body.String()
	if recorder.Code != http.StatusOK || strings.Contains(body, `"opus"`) || strings.Contains(body, "providerModel") {
		t.Fatalf("%d %s", recorder.Code, body)
	}
	want := `{"models":[{"id":"claude:opus","name":"Claude Opus","provider":"claude","available":true,"isDefault":true,"capabilities":["run"]},` +
		`{"id":"codex:default","name":"Codex","provider":"codex","available":false,"isDefault":false,"capabilities":["run"],"unavailableReason":"Codex is signed out."}]}`
	if strings.TrimSpace(body) != want {
		t.Fatalf("body\n got %s\nwant %s", body, want)
	}
}

func TestModelPreferenceEndpoints(t *testing.T) {
	h, store := modelHandler(&modelStartRecorder{}, "")
	recorder, _ := doJSON(t, h, http.MethodGet, "/api/preferences/model", "")
	if recorder.Code != http.StatusOK || strings.TrimSpace(recorder.Body.String()) != `{"modelId":null,"updatedAt":null}` {
		t.Fatalf("empty: %d %s", recorder.Code, recorder.Body)
	}
	recorder, body := doJSON(t, h, http.MethodPut, "/api/preferences/model", `{"modelId":"claude:opus"}`)
	if recorder.Code != http.StatusOK || body["modelId"] != "claude:opus" || body["updatedAt"] != "2026-12-24T08:05:00Z" {
		t.Fatalf("put: %d %s", recorder.Code, recorder.Body)
	}
	if store.saved[entity.LocalPrincipal].ModelID != "claude:opus" {
		t.Fatalf("saved = %+v", store.saved)
	}
	recorder, body = doJSON(t, h, http.MethodGet, "/api/preferences/model", "")
	if body["modelId"] != "claude:opus" {
		t.Fatalf("reload: %s", recorder.Body)
	}
	for _, tc := range []struct {
		body   string
		status int
		code   string
	}{
		{`{"modelId":"codex:default"}`, http.StatusUnprocessableEntity, codeModelUnavailable},
		{`{"modelId":"claude:nope"}`, http.StatusUnprocessableEntity, codeInvalidModel},
		{`{"modelId":""}`, http.StatusUnprocessableEntity, codeInvalidModel},
		{`{"modelId":"claude:opus","extra":1}`, http.StatusBadRequest, codeInvalidRequest},
		{`not json`, http.StatusBadRequest, codeInvalidRequest},
	} {
		recorder, body := doJSON(t, h, http.MethodPut, "/api/preferences/model", tc.body)
		if recorder.Code != tc.status || body["code"] != tc.code {
			t.Errorf("%s: %d %s", tc.body, recorder.Code, recorder.Body)
		}
	}
	// A failed update keeps the previous preference.
	if store.saved[entity.LocalPrincipal].ModelID != "claude:opus" {
		t.Fatalf("saved = %+v", store.saved)
	}

	// "Use workflow defaults": a null modelId or DELETE clears it.
	recorder, _ = doJSON(t, h, http.MethodPut, "/api/preferences/model", `{"modelId":null}`)
	if recorder.Code != http.StatusOK || strings.TrimSpace(recorder.Body.String()) != `{"modelId":null,"updatedAt":null}` {
		t.Fatalf("put null: %d %s", recorder.Code, recorder.Body)
	}
	if _, ok := store.saved[entity.LocalPrincipal]; ok {
		t.Fatalf("still saved: %+v", store.saved)
	}
	doJSON(t, h, http.MethodPut, "/api/preferences/model", `{"modelId":"claude:opus"}`)
	recorder, _ = doJSON(t, h, http.MethodDelete, "/api/preferences/model", "")
	if recorder.Code != http.StatusOK || len(store.saved) != 0 {
		t.Fatalf("delete: %d %s %+v", recorder.Code, recorder.Body, store.saved)
	}
}

func TestPreferencesAreKeyedByTokenPrincipal(t *testing.T) {
	h, store := modelHandler(&modelStartRecorder{}, "secret-token")
	recorder, _ := doJSON(t, h, http.MethodPut, "/api/preferences/model", `{"modelId":"claude:opus"}`)
	if recorder.Code != http.StatusUnauthorized {
		t.Fatalf("without token: %d", recorder.Code)
	}
	recorder = doAuthorized(t, h, http.MethodPut, "/api/preferences/model", `{"modelId":"claude:opus"}`, "secret-token")
	if recorder.Code != http.StatusOK {
		t.Fatalf("with token: %d %s", recorder.Code, recorder.Body)
	}
	for principal := range store.saved {
		if !strings.HasPrefix(principal, "token:") || strings.Contains(principal, "secret") {
			t.Fatalf("principal %q", principal)
		}
	}
}

func TestStartRunWithModel(t *testing.T) {
	runs := &modelStartRecorder{run: entity.Run{ID: "run-1042", State: entity.Running, SelectedModelID: "claude:opus",
		EffectiveModels: map[string]string{"planning": "claude:opus"}}}
	h, _ := modelHandler(runs, "")
	recorder, body := doJSON(t, h, http.MethodPost, "/api/runs",
		`{"workflow":"feature","inputs":{"brief":"do it"},"modelId":"claude:opus","supervise":false}`)
	if recorder.Code != http.StatusCreated || body["id"] != "run-1042" || body["selectedModelId"] != "claude:opus" {
		t.Fatalf("%d %s", recorder.Code, recorder.Body)
	}
	if runs.input.Model == nil || runs.input.Model.ProviderModel != "opus" || !runs.input.Model.Explicit || !runs.input.Unsupervised {
		t.Fatalf("input = %+v", runs.input)
	}
	// Without modelId the saved preference applies; none is saved here.
	recorder, _ = doJSON(t, h, http.MethodPost, "/api/runs", `{"workflow":"feature","inputs":{"brief":"do it"}}`)
	if recorder.Code != http.StatusCreated || runs.input.Model != nil {
		t.Fatalf("%d %+v", recorder.Code, runs.input.Model)
	}
	recorder, body = doJSON(t, h, http.MethodPost, "/api/runs", `{"workflow":"feature","inputs":{"brief":"do it"},"modelId":"codex:default"}`)
	if recorder.Code != http.StatusUnprocessableEntity || body["code"] != codeModelUnavailable {
		t.Fatalf("%d %s", recorder.Code, recorder.Body)
	}
}

func TestInfoReportsFullAccess(t *testing.T) {
	h, _ := modelHandler(&modelStartRecorder{}, "")
	_, body := doJSON(t, h, http.MethodGet, "/api/info", "")
	if body["live"] != true || body["fullAccess"] != true {
		t.Fatalf("info = %v", body)
	}
}
