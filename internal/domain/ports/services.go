package ports

import "ai-workflow-runner/internal/domain/entity"

// RunService executes workflow definitions one run at a time.
type RunService interface {
	Validate(def entity.Definition) error
	Start(def entity.Definition, brief string) (string, error)
	Retry(id string) error
	Cancel(id string) error
	Get(id string) (entity.Run, error)
	List() ([]entity.Run, error)
	// Close interrupts the active run and waits for it to stop.
	Close() error
}

type WorkflowService interface {
	RunWorkflow(id int, params []entity.WorkflowParams) (entity.FinalResult, error)
	RunStep(id int, param entity.WorkflowParams) (entity.AgentResult, error)
	Cancel(id int, force bool) (string, error)
}

type StateryService interface {
	Plan() ([]entity.Pipeline, error)
	Execute(piplines []entity.Pipeline) (entity.FinalResult, error)
	// Retry(piplines []entity.Pipeline,) (entity.FinalResult, error)
}
