package ports

import "ai-workflow-runner/internal/domain/entity"

// RunRepository persists a run and its attempts atomically.
type RunRepository interface {
	// Save stores the run with all of its attempts.
	Save(entity.Run) error
	// SaveAttempt stores the run and only its attempt at index; use it when
	// that is the only attempt that changed.
	SaveAttempt(run entity.Run, index int) error
	// Get returns entity.ErrNotFound when the run does not exist.
	Get(id string) (entity.Run, error)
	// List returns run summaries without attempts, newest first.
	List() ([]entity.Run, error)
}

// ChatRepository persists chats with their messages.
type ChatRepository interface {
	Save(entity.Chat) error
	// Get returns entity.ErrChatNotFound when the chat does not exist.
	Get(id string) (entity.Chat, error)
	// List returns chat summaries without messages, most recently updated first.
	List() ([]entity.Chat, error)
}

// WorkflowRepository stores workflow definitions.
type WorkflowRepository interface {
	// Load returns every stored definition, keyed by ID.
	Load() (map[string]entity.Definition, error)
	// Save creates or replaces a definition.
	Save(entity.Definition) error
	// Delete removes a definition. It returns entity.ErrWorkflowReadOnly when
	// the definition is bundled and entity.ErrWorkflowNotFound when it is absent.
	Delete(id string) error
}
