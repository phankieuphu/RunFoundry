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

// ChatService runs free-form chats with one provider each. Each chat has at
// most one reply in progress; different chats reply in parallel.
type ChatService interface {
	// Providers lists the provider IDs a chat can use.
	Providers() []string
	// Create starts a chat with its first message and returns its ID.
	Create(provider, content string) (string, error)
	// Send adds a user message and starts generating the reply.
	Send(id, content string) error
	// Cancel stops the reply in progress.
	Cancel(id string) error
	Get(id string) (entity.Chat, error)
	List() ([]entity.Chat, error)
	// Close cancels replies in progress and waits for them to stop.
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
