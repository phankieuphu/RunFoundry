package services

import (
	"ai-workflow-runner/internal/domain/entity"
	"ai-workflow-runner/internal/domain/ports"
)

type StateryService struct {
	StateryProviders ports.Provider
	WorkflowService  ports.WorkflowService
}

// Execute implements [ports.StateryService].
func (s StateryService) Execute(piplines []entity.Pipeline) (entity.FinalResult, error) {
	panic("unimplemented")
}

// Plan implements [ports.StateryService].
func (s StateryService) Plan() ([]entity.Pipeline, error) {
	panic("unimplemented")
}

func NewStateryService(provider ports.Provider, workflow_service ports.WorkflowService) ports.StateryService {
	return StateryService{
		StateryProviders: provider,
		WorkflowService:  workflow_service,
	}
}
