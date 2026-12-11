package services

import (
	"errors"
	"testing"

	"ai-workflow-runner/internal/domain/entity"
)

type memoryWorkflows struct {
	stored  map[string]entity.Definition
	bundled map[string]bool
	saveErr error
	deletes []string
}

func (m *memoryWorkflows) Load() (map[string]entity.Definition, error) {
	copied := make(map[string]entity.Definition, len(m.stored))
	for id, definition := range m.stored {
		copied[id] = definition
	}
	return copied, nil
}

func (m *memoryWorkflows) Save(definition entity.Definition) error {
	if m.saveErr != nil {
		return m.saveErr
	}
	m.stored[definition.ID] = definition
	return nil
}

func (m *memoryWorkflows) Delete(id string) error {
	if m.bundled[id] {
		return entity.ErrWorkflowReadOnly
	}
	m.deletes = append(m.deletes, id)
	delete(m.stored, id)
	return nil
}

func validWorkflow(definition entity.Definition, _ entity.WorkflowLookup) error {
	if definition.ID == "" || len(definition.Steps) == 0 {
		return errors.New("bad workflow")
	}
	return nil
}

func workflow(id string) entity.Definition {
	return entity.Definition{Version: 1, ID: id, Steps: []entity.Step{{ID: "s", Provider: "p", Prompt: "x"}}}
}

func newTestWorkflows(t *testing.T, repo *memoryWorkflows) *WorkflowService {
	t.Helper()
	service, err := NewWorkflowService(repo, validWorkflow)
	if err != nil {
		t.Fatal(err)
	}
	return service
}

func TestWorkflowServiceRejectsInvalidStoredWorkflow(t *testing.T) {
	repo := &memoryWorkflows{stored: map[string]entity.Definition{"broken": {ID: "broken"}}}
	if _, err := NewWorkflowService(repo, validWorkflow); err == nil {
		t.Fatal("expected startup to fail on an invalid stored workflow")
	}
}

func TestWorkflowServiceListIsSorted(t *testing.T) {
	repo := &memoryWorkflows{stored: map[string]entity.Definition{"b": workflow("b"), "a": workflow("a"), "c": workflow("c")}}
	list := newTestWorkflows(t, repo).List()
	if len(list) != 3 || list[0].ID != "a" || list[1].ID != "b" || list[2].ID != "c" {
		t.Fatalf("unexpected order: %+v", list)
	}
}

func TestWorkflowServiceCreate(t *testing.T) {
	repo := &memoryWorkflows{stored: map[string]entity.Definition{"a": workflow("a")}}
	service := newTestWorkflows(t, repo)

	if err := service.Create(workflow("a")); !errors.Is(err, entity.ErrWorkflowExists) {
		t.Fatalf("duplicate create: %v", err)
	}
	if err := service.Create(entity.Definition{ID: "bad"}); !errors.Is(err, entity.ErrInvalid) {
		t.Fatalf("invalid create: %v", err)
	}
	if _, ok := repo.stored["bad"]; ok {
		t.Fatal("invalid workflow was saved")
	}
	if err := service.Create(workflow("new")); err != nil {
		t.Fatal(err)
	}
	if _, err := service.Get("new"); err != nil || repo.stored["new"].ID != "new" {
		t.Fatalf("created workflow missing: %v", err)
	}
}

func TestWorkflowServiceCreateKeepsCatalogWhenSaveFails(t *testing.T) {
	repo := &memoryWorkflows{stored: map[string]entity.Definition{}, saveErr: errors.New("disk full")}
	service := newTestWorkflows(t, repo)
	if err := service.Create(workflow("new")); err == nil {
		t.Fatal("expected save error")
	}
	if _, err := service.Get("new"); !errors.Is(err, entity.ErrWorkflowNotFound) {
		t.Fatalf("catalog changed despite save failure: %v", err)
	}
}

func TestWorkflowServiceUpdate(t *testing.T) {
	repo := &memoryWorkflows{stored: map[string]entity.Definition{"a": workflow("a")}}
	service := newTestWorkflows(t, repo)

	if err := service.Update("a", workflow("renamed")); !errors.Is(err, entity.ErrInvalid) {
		t.Fatalf("ID change: %v", err)
	}
	if err := service.Update("missing", workflow("missing")); !errors.Is(err, entity.ErrWorkflowNotFound) {
		t.Fatalf("missing update: %v", err)
	}
	changed := workflow("a")
	changed.Steps[0].Prompt = "changed"
	if err := service.Update("a", changed); err != nil {
		t.Fatal(err)
	}
	if got, _ := service.Get("a"); got.Steps[0].Prompt != "changed" {
		t.Fatalf("update not applied: %+v", got)
	}
}

func TestWorkflowServiceDelete(t *testing.T) {
	repo := &memoryWorkflows{
		stored:  map[string]entity.Definition{"bundled": workflow("bundled"), "mine": workflow("mine")},
		bundled: map[string]bool{"bundled": true},
	}
	service := newTestWorkflows(t, repo)

	if err := service.Delete("missing"); !errors.Is(err, entity.ErrWorkflowNotFound) {
		t.Fatalf("missing delete: %v", err)
	}
	if err := service.Delete("bundled"); !errors.Is(err, entity.ErrWorkflowReadOnly) {
		t.Fatalf("bundled delete: %v", err)
	}
	if _, err := service.Get("bundled"); err != nil {
		t.Fatal("refused delete still removed the workflow")
	}
	if err := service.Delete("mine"); err != nil {
		t.Fatal(err)
	}
	if _, err := service.Get("mine"); !errors.Is(err, entity.ErrWorkflowNotFound) {
		t.Fatalf("deleted workflow still listed: %v", err)
	}
}
