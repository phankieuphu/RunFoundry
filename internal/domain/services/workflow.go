package services

import (
	"fmt"
	"slices"
	"sort"
	"strings"
	"sync"

	"ai-workflow-runner/internal/domain/entity"
	"ai-workflow-runner/internal/domain/ports"
)

// WorkflowService keeps the workflow catalog in memory and writes every change
// through to the repository.
type WorkflowService struct {
	repository ports.WorkflowRepository
	validate   Validator

	mu          sync.RWMutex
	definitions map[string]entity.Definition
}

var _ ports.WorkflowService = (*WorkflowService)(nil)

// Validator checks a definition, finding the workflows its Run workflow steps
// run with lookup. RunService.ValidateWith is one.
type Validator func(def entity.Definition, lookup entity.WorkflowLookup) error

// NewWorkflowService loads every stored definition and checks each one with
// validate, so a broken file stops startup.
func NewWorkflowService(repository ports.WorkflowRepository, validate Validator) (*WorkflowService, error) {
	definitions, err := repository.Load()
	if err != nil {
		return nil, err
	}
	for id, definition := range definitions {
		if err := validate(definition, lookupIn(definitions)); err != nil {
			return nil, fmt.Errorf("workflow %q: %w", id, err)
		}
	}
	return &WorkflowService{repository: repository, validate: validate, definitions: definitions}, nil
}

func lookupIn(definitions map[string]entity.Definition) entity.WorkflowLookup {
	return func(id string) (entity.Definition, bool) {
		definition, ok := definitions[id]
		return definition, ok
	}
}

// Lookup finds a saved workflow, for Run workflow steps.
func (s *WorkflowService) Lookup(id string) (entity.Definition, bool) {
	s.mu.RLock()
	defer s.mu.RUnlock()
	definition, ok := s.definitions[id]
	return definition, ok
}

func (s *WorkflowService) List() []entity.Definition {
	s.mu.RLock()
	defer s.mu.RUnlock()
	list := make([]entity.Definition, 0, len(s.definitions))
	for _, definition := range s.definitions {
		list = append(list, definition)
	}
	sort.Slice(list, func(i, j int) bool { return list[i].ID < list[j].ID })
	return list
}

func (s *WorkflowService) Get(id string) (entity.Definition, error) {
	s.mu.RLock()
	defer s.mu.RUnlock()
	definition, ok := s.definitions[id]
	if !ok {
		return entity.Definition{}, entity.ErrWorkflowNotFound
	}
	return definition, nil
}

func (s *WorkflowService) Create(def entity.Definition) error {
	if err := s.check(def); err != nil {
		return err
	}
	s.mu.Lock()
	defer s.mu.Unlock()
	if _, exists := s.definitions[def.ID]; exists {
		return entity.ErrWorkflowExists
	}
	if err := s.repository.Save(def); err != nil {
		return err
	}
	s.definitions[def.ID] = def
	return nil
}

func (s *WorkflowService) Update(id string, def entity.Definition) error {
	if def.ID != id {
		return fmt.Errorf("%w: workflow ID cannot be changed", entity.ErrInvalid)
	}
	if err := s.check(def); err != nil {
		return err
	}
	s.mu.Lock()
	defer s.mu.Unlock()
	if _, exists := s.definitions[id]; !exists {
		return entity.ErrWorkflowNotFound
	}
	if err := s.repository.Save(def); err != nil {
		return err
	}
	s.definitions[id] = def
	return nil
}

// Delete removes a workflow. Past runs keep their own copy of the definition,
// so their history and retries are unaffected.
func (s *WorkflowService) Delete(id string) error {
	s.mu.Lock()
	defer s.mu.Unlock()
	if _, exists := s.definitions[id]; !exists {
		return entity.ErrWorkflowNotFound
	}
	if users := s.usersOf(id); len(users) > 0 {
		return fmt.Errorf("%w: %s runs this workflow; remove that Run workflow step first", entity.ErrInvalid, strings.Join(users, ", "))
	}
	if err := s.repository.Delete(id); err != nil {
		return err
	}
	delete(s.definitions, id)
	return nil
}

// usersOf lists the workflows with a step that runs workflow id. The caller
// holds s.mu.
func (s *WorkflowService) usersOf(id string) []string {
	var users []string
	for other, definition := range s.definitions {
		if other != id && slices.ContainsFunc(definition.Steps, func(step entity.Step) bool { return step.Uses == id }) {
			users = append(users, other)
		}
	}
	sort.Strings(users)
	return users
}

// check validates def as it would be saved. Workflows that run other
// workflows are checked again with def in place, so a change cannot break
// them, for example by making two workflows run each other.
func (s *WorkflowService) check(def entity.Definition) error {
	if len(def.ID) > 200 {
		return fmt.Errorf("%w: workflow ID must be at most 200 characters", entity.ErrInvalid)
	}
	s.mu.RLock()
	candidate := make(map[string]entity.Definition, len(s.definitions)+1)
	for id, definition := range s.definitions {
		candidate[id] = definition
	}
	s.mu.RUnlock()
	candidate[def.ID] = def
	lookup := lookupIn(candidate)
	if err := s.validate(def, lookup); err != nil {
		return fmt.Errorf("%w: %v", entity.ErrInvalid, err)
	}
	for id, other := range candidate {
		if id == def.ID || !other.UsesWorkflows() {
			continue
		}
		if err := s.validate(other, lookup); err != nil {
			return fmt.Errorf("%w: this change breaks workflow %q: %v", entity.ErrInvalid, id, err)
		}
	}
	return nil
}
