package services

import (
	"context"
	"errors"
	"sync"
	"testing"
	"time"

	"runfoundry/internal/domain/entity"
	"runfoundry/internal/domain/ports"
)

type memoryPreferences struct {
	mu    sync.Mutex
	saved map[string]entity.ModelPreference
}

func (m *memoryPreferences) ModelPreference(_ context.Context, principal string) (entity.ModelPreference, bool, error) {
	m.mu.Lock()
	defer m.mu.Unlock()
	p, ok := m.saved[principal]
	return p, ok, nil
}

func (m *memoryPreferences) SetModelPreference(_ context.Context, principal, modelID string) (entity.ModelPreference, error) {
	m.mu.Lock()
	defer m.mu.Unlock()
	if m.saved == nil {
		m.saved = make(map[string]entity.ModelPreference)
	}
	p := entity.ModelPreference{PrincipalID: principal, ModelID: modelID, UpdatedAt: time.Now().UTC()}
	m.saved[principal] = p
	return p, nil
}

func (m *memoryPreferences) ClearModelPreference(_ context.Context, principal string) error {
	m.mu.Lock()
	defer m.mu.Unlock()
	delete(m.saved, principal)
	return nil
}

var testModels = []entity.AIModel{
	{ID: "claude:opus", Name: "Claude Opus", Provider: "claude", ProviderModel: "opus", IsDefault: true, Capabilities: []string{"run"}},
	{ID: "claude:sonnet", Name: "Claude Sonnet", Provider: "claude", ProviderModel: "sonnet", Capabilities: []string{"run"}},
	{ID: "codex:default", Name: "Codex", Provider: "codex", Capabilities: []string{"run"}},
	{ID: "codex:chat-only", Name: "Codex chat", Provider: "codex", ProviderModel: "x", Capabilities: []string{"chat"}},
}

// countingAvailability reports the providers in up as available.
type countingAvailability struct {
	mu    sync.Mutex
	up    map[string]bool
	calls int
}

func (c *countingAvailability) check(context.Context) (map[string]bool, map[string]string) {
	c.mu.Lock()
	defer c.mu.Unlock()
	c.calls++
	up := make(map[string]bool)
	for k, v := range c.up {
		up[k] = v
	}
	return up, map[string]string{"codex": "codex is signed out"}
}

func newPreferenceService(up map[string]bool) (*ModelPreferenceService, *ModelCatalogService, *countingAvailability) {
	availability := &countingAvailability{up: up}
	catalog := NewModelCatalog(testModels, availability.check, time.Hour)
	return NewModelPreferenceService(catalog, &memoryPreferences{}), catalog, availability
}

func TestModelCatalogCachesAvailability(t *testing.T) {
	_, catalog, availability := newPreferenceService(map[string]bool{"claude": true})
	ctx := context.Background()
	for range 3 {
		models, err := catalog.Models(ctx)
		if err != nil {
			t.Fatal(err)
		}
		if !models[0].Available || models[2].Available || models[2].UnavailableReason != "codex is signed out" {
			t.Fatalf("models = %+v", models)
		}
	}
	if availability.calls != 1 {
		t.Fatalf("availability checked %d times, want 1 (cached)", availability.calls)
	}
	catalog.Refresh()
	if _, err := catalog.Models(ctx); err != nil {
		t.Fatal(err)
	}
	if availability.calls != 2 {
		t.Fatalf("availability checked %d times after Refresh, want 2", availability.calls)
	}
	if _, err := catalog.Lookup(ctx, "claude:nope"); !errors.Is(err, entity.ErrInvalidModel) {
		t.Fatalf("Lookup unknown = %v", err)
	}
}

func TestModelCatalogTTLExpires(t *testing.T) {
	availability := &countingAvailability{up: map[string]bool{"claude": true}}
	catalog := NewModelCatalog(testModels, availability.check, time.Minute)
	now := time.Now()
	catalog.now = func() time.Time { return now }
	catalog.Models(context.Background())
	now = now.Add(2 * time.Minute)
	catalog.Models(context.Background())
	if availability.calls != 2 {
		t.Fatalf("calls = %d, want 2 after the TTL", availability.calls)
	}
}

func TestModelPreferenceValidationAndIsolation(t *testing.T) {
	service, _, _ := newPreferenceService(map[string]bool{"claude": true})
	ctx := context.Background()
	for _, tc := range []struct {
		model string
		want  error
	}{
		{"claude:missing", entity.ErrInvalidModel},
		{"not a model", entity.ErrInvalidModel},
		{"codex:default", entity.ErrModelUnavailable},
	} {
		if _, err := service.Set(ctx, "alice", tc.model); !errors.Is(err, tc.want) {
			t.Errorf("Set(%q) = %v, want %v", tc.model, err, tc.want)
		}
	}
	if _, err := service.Set(ctx, "", "claude:opus"); !errors.Is(err, entity.ErrUnauthenticated) {
		t.Fatalf("Set without principal = %v", err)
	}
	if _, err := service.Set(ctx, "alice", "claude:opus"); err != nil {
		t.Fatal(err)
	}
	if _, err := service.Set(ctx, "bob", "claude:sonnet"); err != nil {
		t.Fatal(err)
	}
	alice, _ := service.Get(ctx, "alice")
	bob, _ := service.Get(ctx, "bob")
	carol, _ := service.Get(ctx, "carol")
	if alice.ModelID != "claude:opus" || bob.ModelID != "claude:sonnet" || carol.ModelID != "" {
		t.Fatalf("alice=%+v bob=%+v carol=%+v", alice, bob, carol)
	}
}

func TestModelPreferenceRejectsModelsThatCannotRun(t *testing.T) {
	service, _, _ := newPreferenceService(map[string]bool{"claude": true, "codex": true})
	if _, err := service.Set(context.Background(), "alice", "codex:chat-only"); !errors.Is(err, entity.ErrModelIncompatible) {
		t.Fatalf("Set chat-only = %v", err)
	}
}

func TestResolveRunModelPrecedence(t *testing.T) {
	up := map[string]bool{"claude": true}
	service, catalog, availability := newPreferenceService(up)
	ctx := context.Background()
	if selection, err := service.Resolve(ctx, "alice", ""); err != nil || selection != nil {
		t.Fatalf("no preference: %+v %v", selection, err)
	}
	service.Set(ctx, "alice", "claude:opus")
	selection, err := service.Resolve(ctx, "alice", "")
	if err != nil || selection.ID != "claude:opus" || selection.ProviderModel != "opus" || selection.Explicit {
		t.Fatalf("preference: %+v %v", selection, err)
	}
	selection, err = service.Resolve(ctx, "alice", "claude:sonnet")
	if err != nil || selection.ID != "claude:sonnet" || !selection.Explicit {
		t.Fatalf("explicit: %+v %v", selection, err)
	}
	// A saved model that became unavailable is reported, not replaced.
	availability.mu.Lock()
	availability.up = map[string]bool{}
	availability.mu.Unlock()
	catalog.Refresh()
	if _, err := service.Resolve(ctx, "alice", ""); !errors.Is(err, entity.ErrModelUnavailable) {
		t.Fatalf("unavailable preference = %v", err)
	}
}

func TestApplyModelPrecedence(t *testing.T) {
	def := entity.Definition{ID: "w", Steps: []entity.Step{
		{ID: "plan", Provider: "claude"},
		{ID: "pinned", Provider: "claude", Model: "claude-haiku-x"},
		{ID: "build", Provider: "codex"},
		{ID: "pr", Provider: "github", Action: "read_pull_request"},
	}}
	effective, err := applyModel(&def, &entity.ModelSelection{ID: "claude:opus", Provider: "claude", ProviderModel: "opus", Explicit: true})
	if err != nil {
		t.Fatal(err)
	}
	want := map[string]string{"plan": "claude:opus", "pinned": "claude:claude-haiku-x", "build": "codex:default"}
	if len(effective) != len(want) {
		t.Fatalf("effective = %v", effective)
	}
	for k, v := range want {
		if effective[k] != v {
			t.Fatalf("effective = %v, want %v", effective, want)
		}
	}
	if def.Steps[0].Model != "opus" || def.Steps[1].Model != "claude-haiku-x" || def.Steps[2].Model != "" {
		t.Fatalf("steps = %+v", def.Steps)
	}

	codexOnly := entity.Definition{ID: "c", Steps: []entity.Step{{ID: "build", Provider: "codex"}}}
	if _, err := applyModel(&codexOnly, &entity.ModelSelection{ID: "claude:opus", Provider: "claude", ProviderModel: "opus", Explicit: true}); !errors.Is(err, entity.ErrModelIncompatible) {
		t.Fatalf("explicit incompatible = %v", err)
	}
	// A preference that fits no step is simply not used.
	effective, err = applyModel(&codexOnly, &entity.ModelSelection{ID: "claude:opus", Provider: "claude", ProviderModel: "opus"})
	if err != nil || effective["build"] != "codex:default" || codexOnly.Steps[0].Model != "" {
		t.Fatalf("preference: %v %v %+v", effective, err, codexOnly.Steps)
	}
	bad := entity.Definition{ID: "b", Steps: []entity.Step{{ID: "a", Provider: "claude"}}}
	if _, err := applyModel(&bad, &entity.ModelSelection{ID: "claude:x", Provider: "claude", ProviderModel: "--dangerous flag"}); !errors.Is(err, entity.ErrInvalidModel) {
		t.Fatalf("unsafe provider model = %v", err)
	}
}

// modelRecorder records the model each prompt ran with.
type modelRecorder struct {
	mu     sync.Mutex
	models []string
}

func (m *modelRecorder) Generate(ctx context.Context, _ string) (string, error) {
	m.mu.Lock()
	defer m.mu.Unlock()
	m.models = append(m.models, ports.ModelOf(ctx).Name)
	return "ok", nil
}

func TestStartWithSelectedModelReachesProvider(t *testing.T) {
	claude := &modelRecorder{}
	service := newTestRunService(t, map[string]ports.Provider{"claude": claude, "codex": &modelRecorder{}})
	def := entity.Definition{Version: 1, ID: "w", Steps: []entity.Step{
		{ID: "plan", Provider: "claude", Prompt: "plan"},
		{ID: "build", Provider: "codex", Prompt: "build {{steps.plan.output}}"},
	}}
	id, err := service.StartWith(def, entity.RunInput{Brief: "b", Unsupervised: true,
		Model: &entity.ModelSelection{ID: "claude:opus", Provider: "claude", ProviderModel: "opus", Explicit: true}})
	if err != nil {
		t.Fatal(err)
	}
	run := waitRun(t, service, id, func(run entity.Run) bool { return run.State == entity.Succeeded })
	if run.SelectedModelID != "claude:opus" || run.EffectiveModels["plan"] != "claude:opus" || run.EffectiveModels["build"] != "codex:default" {
		t.Fatalf("snapshot = %q %v", run.SelectedModelID, run.EffectiveModels)
	}
	claude.mu.Lock()
	defer claude.mu.Unlock()
	if len(claude.models) != 1 || claude.models[0] != "opus" {
		t.Fatalf("claude ran with %v", claude.models)
	}
}

// A saved model that became unavailable, or that a workflow cannot use,
// can be cleared so new runs use the workflow's own defaults again.
func TestClearModelPreferenceRestoresWorkflowDefaults(t *testing.T) {
	service, catalog, availability := newPreferenceService(map[string]bool{"claude": true})
	ctx := context.Background()
	if _, err := service.Set(ctx, "alice", "claude:opus"); err != nil {
		t.Fatal(err)
	}
	availability.mu.Lock()
	availability.up = map[string]bool{}
	availability.mu.Unlock()
	catalog.Refresh()
	if _, err := service.Resolve(ctx, "alice", ""); !errors.Is(err, entity.ErrModelUnavailable) {
		t.Fatalf("unavailable preference = %v", err)
	}
	if err := service.Clear(ctx, ""); !errors.Is(err, entity.ErrUnauthenticated) {
		t.Fatalf("Clear without principal = %v", err)
	}
	if err := service.Clear(ctx, "alice"); err != nil {
		t.Fatal(err)
	}
	if err := service.Clear(ctx, "alice"); err != nil {
		t.Fatalf("clearing twice = %v", err)
	}
	if selection, err := service.Resolve(ctx, "alice", ""); err != nil || selection != nil {
		t.Fatalf("after clear: %+v %v", selection, err)
	}
	if preference, err := service.Get(ctx, "alice"); err != nil || preference.ModelID != "" {
		t.Fatalf("after clear: %+v %v", preference, err)
	}

	// With no preference, a workflow whose steps all set their own model
	// runs unchanged.
	def := entity.Definition{ID: "w", Steps: []entity.Step{{ID: "plan", Provider: "claude", Model: "claude-haiku-x"}}}
	effective, err := applyModel(&def, nil)
	if err != nil || effective["plan"] != "claude:claude-haiku-x" || def.Steps[0].Model != "claude-haiku-x" {
		t.Fatalf("defaults: %v %v %+v", effective, err, def.Steps)
	}
}
