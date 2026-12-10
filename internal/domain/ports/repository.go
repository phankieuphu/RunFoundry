package ports

import "ai-workflow-runner/internal/domain/entity"

// RunRepository persists a run and its attempts atomically.
type RunRepository interface {
	Save(entity.Run) error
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
