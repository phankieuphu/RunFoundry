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
